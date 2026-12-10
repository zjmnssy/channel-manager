package service

import (
	"context"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"

	"github.com/bytedance/gopkg/util/gopool"
)

const (
	channelPushScanInterval  = 15 * time.Second
	channelPushMaxConcurrent = 4
)

var (
	channelPushSchedulerOnce sync.Once
	channelPushRunningTasks  sync.Map
	channelPushRunningSyncs  sync.Map
	channelPushSlots         = make(chan struct{}, channelPushMaxConcurrent)
	channelPushGate          = newChannelPushSiteGate()
)

// channelPushSiteGate keeps the work of one site apart: pushes of a site may
// overlap as before, but none runs while a sub-account synchronization of that
// site runs, and a synchronization runs only while nothing else does.
type channelPushSiteGate struct {
	mu    sync.Mutex
	tasks map[int]int
	syncs map[int]int
}

func newChannelPushSiteGate() *channelPushSiteGate {
	return &channelPushSiteGate{tasks: map[int]int{}, syncs: map[int]int{}}
}

// tryStartTask starts a push run on the site unless a synchronization runs
// there.
func (g *channelPushSiteGate) tryStartTask(siteID int) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.syncs[siteID] > 0 {
		return false
	}
	g.tasks[siteID]++
	return true
}

func (g *channelPushSiteGate) finishTask(siteID int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.tasks[siteID]--
	if g.tasks[siteID] <= 0 {
		delete(g.tasks, siteID)
	}
}

// tryStartSync starts a synchronization run on the site unless any run runs
// there.
func (g *channelPushSiteGate) tryStartSync(siteID int) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.tasks[siteID] > 0 || g.syncs[siteID] > 0 {
		return false
	}
	g.syncs[siteID]++
	return true
}

func (g *channelPushSiteGate) finishSync(siteID int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.syncs[siteID]--
	if g.syncs[siteID] <= 0 {
		delete(g.syncs, siteID)
	}
}

// StartChannelPushScheduler recovers runs a restart interrupted, then scans for
// due push tasks and sub-account synchronizations every 15 seconds. It runs on
// the master node only.
func StartChannelPushScheduler() {
	channelPushSchedulerOnce.Do(func() {
		if !common.IsMasterNode {
			return
		}
		ChannelPushDefaultOptions.MaxRetries = ChannelPushMaxRetriesFromEnv()
		recovered, err := model.RecoverChannelPushRuns(common.GetTimestamp(), "The run was interrupted by a service restart", nil, nil)
		if err != nil {
			common.SysError(common.LogText("channel push recovery failed: %v", err))
		} else if recovered > 0 {
			common.SysLog(common.LogText("channel push runs recovered after restart: count=%d", recovered))
		}
		gopool.Go(func() {
			ticker := time.NewTicker(channelPushScanInterval)
			defer ticker.Stop()
			scanChannelPushTasks()
			for range ticker.C {
				scanChannelPushTasks()
			}
		})
	})
}

// scanChannelPushTasks fails the runs left in running that nothing executes
// any more, then claims the due sub-account synchronizations and push tasks and
// runs each in its own goroutine, at most channelPushMaxConcurrent at a time;
// the rest wait for the next scan.
func scanChannelPushTasks() {
	defer func() {
		if recovered := recover(); recovered != nil {
			common.SysError(common.LogText("channel push scan panicked: %v", recovered))
		}
	}()

	// A task is marked busy before its run is claimed and stays busy until the
	// run is finished, and claims happen only here, so a running record of a
	// task not busy now can no longer be finished by anyone. A synchronization
	// is marked busy by its run ID for the same reason.
	var busyTaskIds []int
	channelPushRunningTasks.Range(func(taskId, _ any) bool {
		busyTaskIds = append(busyTaskIds, taskId.(int))
		return true
	})
	var busyRunIds []int
	channelPushRunningSyncs.Range(func(runId, _ any) bool {
		busyRunIds = append(busyRunIds, runId.(int))
		return true
	})
	healed, err := model.RecoverChannelPushRuns(common.GetTimestamp(), "The run ended without saving its result", busyTaskIds, busyRunIds)
	if err != nil {
		common.SysError(common.LogText("channel push stranded run recovery failed: %v", err))
	} else if healed > 0 {
		common.SysLog(common.LogText("channel push stranded runs recovered: count=%d", healed))
	}

	scanChannelPushSubAccountSyncs()

	tasks, err := model.ListDueChannelPushTasks(common.GetTimestamp(), channelPushMaxConcurrent*4)
	if err != nil {
		common.SysError(common.LogText("channel push scan failed: %v", err))
		return
	}
	for _, task := range tasks {
		if _, running := channelPushRunningTasks.LoadOrStore(task.Id, struct{}{}); running {
			continue
		}
		if !channelPushGate.tryStartTask(task.SiteId) {
			channelPushRunningTasks.Delete(task.Id)
			continue
		}
		select {
		case channelPushSlots <- struct{}{}:
		default:
			channelPushRunningTasks.Delete(task.Id)
			channelPushGate.finishTask(task.SiteId)
			return
		}
		run, ok, err := model.ClaimChannelPushRun(task, common.GetTimestamp())
		if err != nil || !ok {
			if err != nil {
				common.SysError(common.LogText("channel push claim failed: task=%d error=%v", task.Id, err))
			}
			<-channelPushSlots
			channelPushRunningTasks.Delete(task.Id)
			channelPushGate.finishTask(task.SiteId)
			continue
		}
		gopool.Go(func() {
			defer func() {
				<-channelPushSlots
				channelPushRunningTasks.Delete(task.Id)
				channelPushGate.finishTask(task.SiteId)
			}()
			ExecuteChannelPushRun(context.Background(), run, ChannelPushDefaultOptions)
			common.SysLog(common.LogText("channel push run finished: task=%d run=%d status=%s", task.Id, run.Id, run.Status))
		})
	}
}

// scanChannelPushSubAccountSyncs claims the due synchronizations and runs each
// in its own goroutine within the shared concurrency limit. A site busy with
// anything else waits for the next scan.
func scanChannelPushSubAccountSyncs() {
	syncs, err := model.ListDueChannelPushSubAccountSyncs(common.GetTimestamp(), channelPushMaxConcurrent*4)
	if err != nil {
		common.SysError(common.LogText("channel push sub-account sync scan failed: %v", err))
		return
	}
	for _, sync := range syncs {
		if !channelPushGate.tryStartSync(sync.SiteId) {
			continue
		}
		select {
		case channelPushSlots <- struct{}{}:
		default:
			channelPushGate.finishSync(sync.SiteId)
			return
		}
		run, ok, err := model.ClaimChannelPushSubAccountSync(sync, common.GetTimestamp())
		if err != nil || !ok {
			if err != nil {
				common.SysError(common.LogText("channel push sub-account sync claim failed: sync=%d error=%v", sync.Id, err))
			}
			<-channelPushSlots
			channelPushGate.finishSync(sync.SiteId)
			continue
		}
		channelPushRunningSyncs.Store(run.Id, struct{}{})
		gopool.Go(func() {
			defer func() {
				<-channelPushSlots
				channelPushRunningSyncs.Delete(run.Id)
				channelPushGate.finishSync(sync.SiteId)
			}()
			ExecuteChannelPushSubAccountSync(context.Background(), run, ChannelPushDefaultOptions)
			common.SysLog(common.LogText("channel push sub-account sync finished: run=%d site=%d status=%s",
				run.Id, run.SiteId, run.Status))
		})
	}
}
