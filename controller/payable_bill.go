package controller

import (
	"errors"
	"slices"
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

// parsePayableMessage 解析存成 JSON 的 common.Message，空串或无法解析时返回 nil。
func parsePayableMessage(raw string) *common.Message {
	if raw == "" {
		return nil
	}
	var message common.Message
	if err := common.UnmarshalJsonStr(raw, &message); err != nil {
		return nil
	}
	return &message
}

// parsePayableUsageFilter 读取明细和提供商账单共用的筛选参数，参数不合法时已回复错误并返回 false。
// provider_ids 允许 0（未知提供商）。渠道供应商只能看提供商是本人的行：提供商固定为本人，带站点或提供商筛选的请求一律不合法，
// 以免按站点筛选试出各行属于哪个站点。sub_account_ids 只有渠道供应商能带，每个值是 0（不属于任何子账号）或本人名下
// （含已删除）的子账号 ID，按生效子账号筛选。提供商子账号只能看自己的行：提供商固定为主账号、子账号固定为本人，
// 并排除按使用明细结算的站点天的行（ExcludeUsageSettled），任何筛选参数都不合法。
func parsePayableUsageFilter(c *gin.Context) (model.PayableUsageFilter, bool) {
	var filter model.PayableUsageFilter
	startDate, endDate, ok := parseReceivableDateRange(c)
	if !ok {
		return filter, false
	}
	filter.StartDate, filter.EndDate = startDate, endDate

	siteIDs, ok := parseReceivableIDList(c.Query("site_ids"), 1)
	if !ok {
		common.ApiErrorT(c, "Invalid parameters")
		return filter, false
	}
	providerIDs, ok := parseReceivableIDList(c.Query("provider_ids"), 0)
	if !ok {
		common.ApiErrorT(c, "Invalid parameters")
		return filter, false
	}
	switch c.GetInt("role") {
	case common.RoleChannelSupplierUser:
		if len(siteIDs) > 0 || len(providerIDs) > 0 {
			common.ApiErrorT(c, "Invalid parameters")
			return filter, false
		}
		subAccountIDs, ok := parseReceivableIDList(c.Query("sub_account_ids"), 0)
		if !ok {
			common.ApiErrorT(c, "Invalid parameters")
			return filter, false
		}
		if len(subAccountIDs) > 0 {
			allowedIDs, err := model.SubAccountIDs(c.GetInt("id"), true)
			if err != nil {
				common.ApiError(c, err)
				return filter, false
			}
			for _, id := range subAccountIDs {
				if id != 0 && !slices.Contains(allowedIDs, id) {
					common.ApiErrorT(c, "Invalid parameters")
					return filter, false
				}
			}
		}
		filter.SubAccountIDs = subAccountIDs
		filter.ProviderIDs = []int{c.GetInt("id")}
		return filter, true
	case common.RoleSupplierSubAccountUser:
		if len(siteIDs) > 0 || len(providerIDs) > 0 || c.Query("sub_account_ids") != "" {
			common.ApiErrorT(c, "Invalid parameters")
			return filter, false
		}
		// 主账号与本人都在库里：会话与可选登录已核对主账号有效，这里按库里的关系收窄。
		user, err := model.GetUserById(c.GetInt("id"), false)
		if err != nil {
			common.ApiError(c, err)
			return filter, false
		}
		filter.ProviderIDs = []int{user.ParentUserId}
		filter.SubAccountIDs = []int{user.Id}
		filter.ExcludeUsageSettled = true
		return filter, true
	}
	if c.Query("sub_account_ids") != "" {
		common.ApiErrorT(c, "Invalid parameters")
		return filter, false
	}
	filter.SiteIDs, filter.ProviderIDs = siteIDs, providerIDs
	return filter, true
}

// parsePayableSubAccountFilter 读取提供商查看名下子账号明细与账单的筛选参数，参数不合法时已回复错误并返回 false。
// 提供商固定为本人，不接受站点或提供商筛选；sub_account_ids 不收 0，每个值必须是本人名下（含已删除）的子账号 ID，
// 空 = 全部子账号。只取生效子账号的行（SubAccountsOnly），排除按使用明细结算的站点天的行（ExcludeUsageSettled）；
// 拉取未完成的行在子账号明细里照常列出（counted 为 false），子账号账单只计完整拉取的行。
func parsePayableSubAccountFilter(c *gin.Context) (model.PayableUsageFilter, bool) {
	var filter model.PayableUsageFilter
	startDate, endDate, ok := parseReceivableDateRange(c)
	if !ok {
		return filter, false
	}
	filter.StartDate, filter.EndDate = startDate, endDate
	if c.Query("site_ids") != "" || c.Query("provider_ids") != "" {
		common.ApiErrorT(c, "Invalid parameters")
		return filter, false
	}
	subAccountIDs, ok := parseReceivableIDList(c.Query("sub_account_ids"), 1)
	if !ok {
		common.ApiErrorT(c, "Invalid parameters")
		return filter, false
	}
	if len(subAccountIDs) > 0 {
		allowedIDs, err := model.SubAccountIDs(c.GetInt("id"), true)
		if err != nil {
			common.ApiError(c, err)
			return filter, false
		}
		for _, id := range subAccountIDs {
			if !slices.Contains(allowedIDs, id) {
				common.ApiErrorT(c, "Invalid parameters")
				return filter, false
			}
		}
	}
	filter.SubAccountIDs = subAccountIDs
	filter.ProviderIDs = []int{c.GetInt("id")}
	filter.SubAccountsOnly = true
	filter.ExcludeUsageSettled = true
	return filter, true
}

type payablePullTaskView struct {
	model.PayablePullTaskSummary
	DeltaAmount *string `json:"delta_amount"`
	UsedAmount  *string `json:"used_amount"`
}

type payablePullSiteView struct {
	model.PayablePullSite
	Error *common.Message `json:"error"`
	Note  *common.Message `json:"note"`
}

type payableUsageView struct {
	model.PayableUsageRow
	DeltaAmount      *string `json:"delta_amount"`
	UsedAmount       string  `json:"used_amount"`
	LocalChannelId   int     `json:"local_channel_id"`   // 站点渠道名称结尾推送标记里的平台渠道 ID；没有本站点的标记时为 0
	LocalChannelName *string `json:"local_channel_name"` // 平台渠道当前的名称；没有平台渠道 ID 或平台上已没有这个渠道时为 null
}

// payableSupplierUsageView 是渠道供应商看到的一行明细：明细视图去掉站点 ID、名称、地址与拉取进度 ID（同一进度的行属于同一个站点）。
// 字段逐个列出，明细以后新增的字段不会自动给渠道供应商。
type payableSupplierUsageView struct {
	Id                  int      `json:"id"`
	TaskId              int      `json:"task_id"`
	BillDate            int      `json:"bill_date"`
	RemoteChannelId     int      `json:"remote_channel_id"`
	RemoteChannelName   string   `json:"remote_channel_name"`
	RemoteChannelStatus *int     `json:"remote_channel_status"`
	RemoteChannelGroup  string   `json:"remote_channel_group"`
	UsedQuota           int64    `json:"used_quota"`
	DeltaQuota          *int64   `json:"delta_quota"`
	DeltaFlag           string   `json:"delta_flag"`
	QuotaPerUnit        int64    `json:"quota_per_unit"`
	ProviderId          int      `json:"provider_id"`
	ProviderName        string   `json:"provider_name"`
	ProviderSource      string   `json:"provider_source"`
	PayableDiscount     *float64 `json:"payable_discount"`
	SubAccountUserId    int      `json:"sub_account_user_id"`
	SubAccountUsername  string   `json:"sub_account_username"`
	SyncedAt            int64    `json:"synced_at"`
	CreatedTime         int64    `json:"created_time"`
	UpdatedTime         int64    `json:"updated_time"`
	Counted             bool     `json:"counted"`
	Manual              bool     `json:"manual"`
	UsageSettled        bool     `json:"usage_settled"`
	DeltaAmount         *string  `json:"delta_amount"`
	UsedAmount          string   `json:"used_amount"`
	LocalChannelId      int      `json:"local_channel_id"`
	LocalChannelName    *string  `json:"local_channel_name"`
}

// newPayableSupplierUsageViews 把明细视图转成渠道供应商看到的视图。
func newPayableSupplierUsageViews(views []payableUsageView) []payableSupplierUsageView {
	supplierViews := make([]payableSupplierUsageView, len(views))
	for i, view := range views {
		supplierViews[i] = payableSupplierUsageView{
			Id: view.Id, TaskId: view.TaskId, BillDate: view.BillDate,
			RemoteChannelId: view.RemoteChannelId, RemoteChannelName: view.RemoteChannelName,
			RemoteChannelStatus: view.RemoteChannelStatus, RemoteChannelGroup: view.RemoteChannelGroup,
			UsedQuota: view.UsedQuota, DeltaQuota: view.DeltaQuota, DeltaFlag: view.DeltaFlag, QuotaPerUnit: view.QuotaPerUnit,
			ProviderId: view.ProviderId, ProviderName: view.ProviderName, ProviderSource: view.ProviderSource,
			PayableDiscount: view.PayableDiscount, SubAccountUserId: view.SubAccountUserId, SubAccountUsername: view.SubAccountUsername,
			SyncedAt: view.SyncedAt, CreatedTime: view.CreatedTime, UpdatedTime: view.UpdatedTime,
			Counted: view.Counted, Manual: view.Manual, UsageSettled: view.UsageSettled,
			DeltaAmount: view.DeltaAmount, UsedAmount: view.UsedAmount,
			LocalChannelId: view.LocalChannelId, LocalChannelName: view.LocalChannelName,
		}
	}
	return supplierViews
}

// payableSubAccountUsageView 是提供商看到的子账号明细的一行：字段与渠道供应商的明细视图相同（含子账号两列）。
type payableSubAccountUsageView payableSupplierUsageView

// newPayableSubAccountUsageViews 把明细视图转成提供商的子账号明细视图。
func newPayableSubAccountUsageViews(views []payableUsageView) []payableSubAccountUsageView {
	supplierViews := newPayableSupplierUsageViews(views)
	subAccountViews := make([]payableSubAccountUsageView, len(supplierViews))
	for i, view := range supplierViews {
		subAccountViews[i] = payableSubAccountUsageView(view)
	}
	return subAccountViews
}

// payableSubAccountSelfUsageView 是提供商子账号看到的自己的一行明细：在渠道供应商视图上去掉折扣与提供商的各列，
// 也不含子账号两列（它的行都属于它自己）。
type payableSubAccountSelfUsageView struct {
	Id                  int     `json:"id"`
	TaskId              int     `json:"task_id"`
	BillDate            int     `json:"bill_date"`
	RemoteChannelId     int     `json:"remote_channel_id"`
	RemoteChannelName   string  `json:"remote_channel_name"`
	RemoteChannelStatus *int    `json:"remote_channel_status"`
	RemoteChannelGroup  string  `json:"remote_channel_group"`
	UsedQuota           int64   `json:"used_quota"`
	DeltaQuota          *int64  `json:"delta_quota"`
	DeltaFlag           string  `json:"delta_flag"`
	QuotaPerUnit        int64   `json:"quota_per_unit"`
	SyncedAt            int64   `json:"synced_at"`
	CreatedTime         int64   `json:"created_time"`
	UpdatedTime         int64   `json:"updated_time"`
	Counted             bool    `json:"counted"`
	UsageSettled        bool    `json:"usage_settled"`
	DeltaAmount         *string `json:"delta_amount"`
	UsedAmount          string  `json:"used_amount"`
	LocalChannelId      int     `json:"local_channel_id"`
	LocalChannelName    *string `json:"local_channel_name"`
}

// newPayableSubAccountSelfUsageViews 把明细视图转成提供商子账号看到的自己的视图。
func newPayableSubAccountSelfUsageViews(views []payableUsageView) []payableSubAccountSelfUsageView {
	supplierViews := newPayableSupplierUsageViews(views)
	selfViews := make([]payableSubAccountSelfUsageView, len(supplierViews))
	for i, view := range supplierViews {
		selfViews[i] = payableSubAccountSelfUsageView{
			Id: view.Id, TaskId: view.TaskId, BillDate: view.BillDate,
			RemoteChannelId: view.RemoteChannelId, RemoteChannelName: view.RemoteChannelName,
			RemoteChannelStatus: view.RemoteChannelStatus, RemoteChannelGroup: view.RemoteChannelGroup,
			UsedQuota: view.UsedQuota, DeltaQuota: view.DeltaQuota, DeltaFlag: view.DeltaFlag, QuotaPerUnit: view.QuotaPerUnit,
			SyncedAt: view.SyncedAt, CreatedTime: view.CreatedTime, UpdatedTime: view.UpdatedTime,
			Counted: view.Counted, UsageSettled: view.UsageSettled,
			DeltaAmount: view.DeltaAmount, UsedAmount: view.UsedAmount,
			LocalChannelId: view.LocalChannelId, LocalChannelName: view.LocalChannelName,
		}
	}
	return selfViews
}

// payableBillAmountView 是一行账单的金额(折前)、应付折扣与应付金额，提供商账单与子账号账单共用；
// 折扣的“多个”“未设置”与应付金额的规则见 model.PayableProviderBill。
type payableBillAmountView struct {
	Amount          string   `json:"amount"`
	Discount        *float64 `json:"discount"`
	DiscountMixed   bool     `json:"discount_mixed"`
	DiscountMissing bool     `json:"discount_missing"`
	PayableAmount   *string  `json:"payable_amount"`
}

// newPayableBillAmountView 把账单汇总的额度、折扣与应付金额转成视图，金额保留六位小数；没有应付金额时为 null。
func newPayableBillAmountView(bill model.PayableProviderBill) payableBillAmountView {
	view := payableBillAmountView{
		Amount:   model.ReceivableAmount(bill.DeltaQuota, bill.QuotaPerUnit).StringFixed(6),
		Discount: bill.Discount, DiscountMixed: bill.DiscountMixed, DiscountMissing: bill.DiscountMissing,
	}
	if bill.PayableAmount != nil {
		payable := bill.PayableAmount.StringFixed(6)
		view.PayableAmount = &payable
	}
	return view
}

type payableProviderBillView struct {
	BillDate         int    `json:"bill_date"`
	ProviderId       int    `json:"provider_id"`
	ProviderName     string `json:"provider_name"`
	SettlementMethod string `json:"settlement_method,omitempty"` // 这一行的结算方式：channel 或 usage；渠道供应商的账单不分结算方式，没有这个字段
	payableBillAmountView
}

// payableSubAccountBillView 是提供商看到的子账号账单的一行：日期与子账号，加上与提供商账单相同的金额、折扣与应付金额字段。
type payableSubAccountBillView struct {
	BillDate           int    `json:"bill_date"`
	SubAccountUserId   int    `json:"sub_account_user_id"`
	SubAccountUsername string `json:"sub_account_username"`
	payableBillAmountView
}

// payableSubAccountSelfBillView 是提供商子账号看到的自己的账单：只有账单日期与金额(折前)，字段名同提供商账单。
type payableSubAccountSelfBillView struct {
	BillDate int    `json:"bill_date"`
	Amount   string `json:"amount"`
}

// newPayableUsageViews 把明细行转成接口视图（导出也用它确定平台渠道）：算出金额，并按站点渠道名称结尾的推送标记填上平台渠道 ID 与它在平台上当前的名称。
// 标记里的站点必须是本行的站点，与渠道推送、提供商解析认定平台渠道的方式相同。
func newPayableUsageViews(rows []model.PayableUsageRow) ([]payableUsageView, error) {
	views := make([]payableUsageView, len(rows))
	localIDs := make([]int, 0, len(rows))
	for i, row := range rows {
		views[i] = payableUsageView{PayableUsageRow: row,
			UsedAmount: model.ReceivableAmount(row.UsedQuota, row.QuotaPerUnit).StringFixed(6)}
		if row.DeltaQuota != nil {
			delta := model.ReceivableAmount(*row.DeltaQuota, row.QuotaPerUnit).StringFixed(6)
			views[i].DeltaAmount = &delta
		}
		if siteID, localID, ok := service.ParseChannelPushMarker(row.RemoteChannelName); ok && siteID == row.SiteId {
			views[i].LocalChannelId = localID
			localIDs = append(localIDs, localID)
		}
	}
	names, err := model.PayableLocalChannelNames(localIDs)
	if err != nil {
		return nil, err
	}
	for i := range views {
		if name, ok := names[views[i].LocalChannelId]; ok {
			views[i].LocalChannelName = &name
		}
	}
	return views, nil
}

func GetPayablePullTasks(c *gin.Context) {
	pageInfo := common.GetPageQuery(c)
	tasks, total, err := model.ListPayablePullTasks(pageInfo.GetStartIdx(), pageInfo.GetPageSize())
	if err != nil {
		common.ApiError(c, err)
		return
	}
	views := make([]payablePullTaskView, len(tasks))
	for i, task := range tasks {
		views[i].PayablePullTaskSummary = task
		// 任务结束前还有进度在拉取，合计不是最终值，不给金额。
		if task.Status == model.PayableTaskRunning {
			continue
		}
		delta := model.ReceivableAmount(task.DeltaQuota, model.ReceivableBillQuotaPerUnit).StringFixed(6)
		used := model.ReceivableAmount(task.UsedQuota, model.ReceivableBillQuotaPerUnit).StringFixed(6)
		views[i].DeltaAmount, views[i].UsedAmount = &delta, &used
	}
	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(views)
	common.ApiSuccess(c, pageInfo)
}

func GetPayablePullTaskSites(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		common.ApiErrorT(c, "Invalid ID")
		return
	}
	sites, err := model.ListPayablePullSites(id)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	views := make([]payablePullSiteView, len(sites))
	for i, site := range sites {
		views[i] = payablePullSiteView{PayablePullSite: site, Error: parsePayableMessage(site.LastError), Note: parsePayableMessage(site.Note)}
	}
	common.ApiSuccess(c, views)
}

func GetPayableUsages(c *gin.Context) {
	filter, ok := parsePayableUsageFilter(c)
	if !ok {
		return
	}
	pageInfo := common.GetPageQuery(c)
	rows, total, err := model.ListPayableUsages(filter, pageInfo.GetStartIdx(), pageInfo.GetPageSize())
	if err != nil {
		common.ApiError(c, err)
		return
	}
	views, err := newPayableUsageViews(rows)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	pageInfo.SetTotal(int(total))
	switch c.GetInt("role") {
	case common.RoleChannelSupplierUser:
		pageInfo.SetItems(newPayableSupplierUsageViews(views))
	case common.RoleSupplierSubAccountUser:
		pageInfo.SetItems(newPayableSubAccountSelfUsageViews(views))
	default:
		pageInfo.SetItems(views)
	}
	common.ApiSuccess(c, pageInfo)
}

// GetPayableSubAccountUsages 返回提供商名下的子账号明细：只含生效子账号的行，不含按使用明细结算的站点天的行；
// 拉取未完成的行照常列出，counted 为 false。
func GetPayableSubAccountUsages(c *gin.Context) {
	filter, ok := parsePayableSubAccountFilter(c)
	if !ok {
		return
	}
	pageInfo := common.GetPageQuery(c)
	rows, total, err := model.ListPayableUsages(filter, pageInfo.GetStartIdx(), pageInfo.GetPageSize())
	if err != nil {
		common.ApiError(c, err)
		return
	}
	views, err := newPayableUsageViews(rows)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(newPayableSubAccountUsageViews(views))
	common.ApiSuccess(c, pageInfo)
}

// GetPayableSubAccountBills 返回提供商名下按“账单日期 × 子账号”汇总的账单，只计渠道明细结算的完整拉取行。
func GetPayableSubAccountBills(c *gin.Context) {
	filter, ok := parsePayableSubAccountFilter(c)
	if !ok {
		return
	}
	pageInfo := common.GetPageQuery(c)
	bills, total, err := model.ListPayableSubAccountBills(filter, pageInfo.GetStartIdx(), pageInfo.GetPageSize())
	if err != nil {
		common.ApiError(c, err)
		return
	}
	views := make([]payableSubAccountBillView, len(bills))
	for i, bill := range bills {
		views[i] = payableSubAccountBillView{BillDate: bill.BillDate, SubAccountUserId: bill.SubAccountUserId,
			SubAccountUsername: bill.SubAccountUsername, payableBillAmountView: newPayableBillAmountView(bill.PayableProviderBill)}
	}
	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(views)
	common.ApiSuccess(c, pageInfo)
}

func GetPayableProviderBills(c *gin.Context) {
	// 子账号筛选只属于渠道消费明细；账单按提供商或子账号汇总，带这个参数是非法请求。
	if c.Query("sub_account_ids") != "" {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	filter, ok := parsePayableUsageFilter(c)
	if !ok {
		return
	}
	// 提供商子账号的账单只有账单日期与金额(折前)：它的行都归属于它，按子账号账单汇总后去掉其余字段。
	if c.GetInt("role") == common.RoleSupplierSubAccountUser {
		pageInfo := common.GetPageQuery(c)
		bills, total, err := model.ListPayableSubAccountBills(filter, pageInfo.GetStartIdx(), pageInfo.GetPageSize())
		if err != nil {
			common.ApiError(c, err)
			return
		}
		views := make([]payableSubAccountSelfBillView, len(bills))
		for i, bill := range bills {
			views[i] = payableSubAccountSelfBillView{BillDate: bill.BillDate,
				Amount: model.ReceivableAmount(bill.DeltaQuota, bill.QuotaPerUnit).StringFixed(6)}
		}
		pageInfo.SetTotal(int(total))
		pageInfo.SetItems(views)
		common.ApiSuccess(c, pageInfo)
		return
	}
	// 渠道供应商的账单不分结算方式，同一天的两种合成一行；全平台站点的同步情况也不给渠道供应商。
	supplier := c.GetInt("role") == common.RoleChannelSupplierUser
	filter.MergeMethods = supplier
	pageInfo := common.GetPageQuery(c)
	bills, total, err := model.ListPayableProviderBills(filter, pageInfo.GetStartIdx(), pageInfo.GetPageSize())
	if err != nil {
		common.ApiError(c, err)
		return
	}
	views := make([]payableProviderBillView, len(bills))
	for i, bill := range bills {
		views[i] = payableProviderBillView{BillDate: bill.BillDate, ProviderId: bill.ProviderId, ProviderName: bill.ProviderName,
			SettlementMethod: bill.Method, payableBillAmountView: newPayableBillAmountView(bill)}
	}
	page := gin.H{"page": pageInfo.GetPage(), "page_size": pageInfo.GetPageSize(), "total": total, "items": views}
	if supplier {
		common.ApiSuccess(c, page)
		return
	}
	incomplete, mismatched, err := model.CountPayablePullGaps(filter)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	unsynced, err := model.CountPayableUnsyncedUsageSites(filter)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	page["incomplete_site_count"], page["mismatch_site_count"], page["unsynced_usage_site_count"] = incomplete, mismatched, unsynced
	common.ApiSuccess(c, page)
}

func GetPayableOptions(c *gin.Context) {
	sites, err := model.ListReceivableBillSiteOptions()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	providers, err := model.ListPayableProviderOptions()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"sites": sites, "providers": providers})
}

// SetPayableUsageProvider 手动设置一行明细的提供商；provider_id 为 0 表示清除该站点渠道的手动设置。
func SetPayableUsageProvider(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		common.ApiErrorT(c, "Invalid ID")
		return
	}
	// 指针区分缺少或为 null 的 provider_id 与显式的 0（清除手动设置）：前者是非法参数，不能当作清除。
	var input struct {
		ProviderId *int `json:"provider_id"`
	}
	if err := common.DecodeJson(c.Request.Body, &input); err != nil || input.ProviderId == nil || *input.ProviderId < 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	providerID := *input.ProviderId

	action := "payable_bill.set_provider"
	if providerID == 0 {
		action = "payable_bill.clear_provider"
	}
	params := model.AuditFields{"usage_id": id, "provider_id": providerID}
	success := false
	defer func() {
		content := auditContentEN(action, params)
		if !success {
			content = "Failed to set the provider of channel usage"
		}
		model.RecordOperationAuditLog(c.GetInt("id"), c.GetInt("role"), content, c.ClientIP(), action, params,
			auditOperatorInfo(c), &model.AuditRequestInfo{
				Method: c.Request.Method, Route: c.FullPath(), Status: c.Writer.Status(), Success: success,
			}, c)
		markAuditLogged(c)
	}()

	before, after, err := model.SetPayableUsageProvider(id, providerID, common.GetTimestamp())
	if before.Id != 0 {
		params["site_id"] = before.SiteId
		params["site_name"] = before.SiteName
		params["remote_channel_id"] = before.RemoteChannelId
		params["remote_channel_name"] = before.RemoteChannelName
		params["bill_date"] = before.BillDate
		params["previous_provider_id"] = before.ProviderId
		params["previous_provider_name"] = before.ProviderName
		params["previous_discount"] = before.PayableDiscount
	}
	switch {
	case errors.Is(err, model.ErrPayableUsageNotFound):
		params["failure_reason"] = "not_found"
		common.ApiErrorT(c, err.Error())
		return
	case errors.Is(err, model.ErrPayableProviderInvalid):
		params["failure_reason"] = "invalid_provider"
		common.ApiErrorT(c, err.Error())
		return
	case err != nil:
		params["failure_reason"] = "database_error"
		common.ApiError(c, err)
		return
	}
	// 改动已提交：之后重读这一行失败，也不能把审计记成失败。
	success = true
	params["provider_name"] = after.ProviderName
	params["discount"] = after.PayableDiscount

	row, err := model.GetPayableUsageRow(id)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	views, err := newPayableUsageViews([]model.PayableUsageRow{row})
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, views[0])
}
