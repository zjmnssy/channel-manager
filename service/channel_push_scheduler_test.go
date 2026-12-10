package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestChannelPushSiteGate(t *testing.T) {
	gate := newChannelPushSiteGate()

	// Pushes of one site may overlap, but keep a synchronization out.
	assert.True(t, gate.tryStartTask(1))
	assert.True(t, gate.tryStartTask(1))
	assert.False(t, gate.tryStartSync(1))
	gate.finishTask(1)
	assert.False(t, gate.tryStartSync(1))
	gate.finishTask(1)
	assert.True(t, gate.tryStartSync(1))

	// A synchronization keeps every other run of its site out.
	assert.False(t, gate.tryStartTask(1))
	assert.False(t, gate.tryStartSync(1))
	gate.finishSync(1)
	assert.True(t, gate.tryStartTask(1))
	gate.finishTask(1)
	assert.True(t, gate.tryStartSync(1))

	// Sites do not affect each other.
	assert.True(t, gate.tryStartTask(2))
	assert.True(t, gate.tryStartTask(3))
	assert.False(t, gate.tryStartSync(3))
	assert.False(t, gate.tryStartSync(2))
	gate.finishSync(2)
	gate.finishSync(1)
	gate.finishTask(2)
	gate.finishTask(3)
	assert.True(t, gate.tryStartSync(2))
	assert.True(t, gate.tryStartSync(3))
	gate.finishSync(2)
	gate.finishSync(3)
}
