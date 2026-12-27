package monitor

import (
	"sync"
	"time"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/mem"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

// Initialize the delta baseline once. We never delay a request for a second CPU read.
func init() {
	if _, err := cpu.Percent(0, false); err == nil {
		sample.at = time.Now().Add(-time.Second)
	}
}

var sample struct {
	sync.Mutex
	at   time.Time
	host sandbox.Machine
}

// Percent(0) computes the delta from the previous read without sleeping.
func Machine(volume sandbox.VolumeStatus) sandbox.Machine {
	sample.Lock()
	defer sample.Unlock()
	if time.Since(sample.at) >= time.Second {
		m := sandbox.Machine{}
		if p, err := cpu.Percent(0, false); err == nil && len(p) > 0 && !sample.at.IsZero() {
			m.CPUPercent = &p[0]
		}
		if v, err := mem.VirtualMemory(); err == nil && v.Available <= v.Total {
			m.MemoryTotal = v.Total
			m.MemoryUsed = v.Total - v.Available
		}
		sample.host = m
		sample.at = time.Now()
	}
	m := sample.host
	m.Volume = volume
	return m
}
