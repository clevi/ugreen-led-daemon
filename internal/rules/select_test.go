package rules

import "testing"

func TestBayState(t *testing.T) {
	c := Thresholds{Unit: Celsius, Warm: 45, Hot: 50}
	f := Thresholds{Unit: Fahrenheit, Warm: 113, Hot: 122}
	online := Bay{Configured: true, Present: true, ZFS: ZFSOnline}
	withTemp := func(b Bay, celsius float64) Bay {
		b.TempKnown, b.TempCelsius = true, celsius
		return b
	}
	tests := []struct {
		name string
		bay  Bay
		t    Thresholds
		want State
	}{
		// One row of the README's bay table each.
		{"EMPTY: no drive configured", Bay{}, c, DiskEmpty},
		{"FAULT: configured drive missing", Bay{Configured: true}, c, DiskFault},
		{"FAULT: ZFS state isn't ONLINE", Bay{Configured: true, Present: true, ZFS: ZFSUnhealthy}, c, DiskFault},
		{"HOT: at ULD_TEMP_HOT", withTemp(online, 50), c, DiskHot},
		{"WARM: at ULD_TEMP_WARM", withTemp(online, 45), c, DiskWarm},
		{"UNUSED: present, in no pool", Bay{Configured: true, Present: true}, c, DiskUnused},
		{"OK: present and ONLINE", online, c, DiskOK},

		// Priority: the higher row wins when several hold.
		{"EMPTY beats everything", Bay{ZFS: ZFSUnhealthy, TempKnown: true, TempCelsius: 90}, c, DiskEmpty},
		{"FAULT beats HOT", withTemp(Bay{Configured: true, Present: true, ZFS: ZFSUnhealthy}, 60), c, DiskFault},
		{"missing beats a stale HOT reading", withTemp(Bay{Configured: true, ZFS: ZFSOnline}, 60), c, DiskFault},
		{"HOT beats UNUSED", withTemp(Bay{Configured: true, Present: true}, 55), c, DiskHot},
		{"WARM beats UNUSED", withTemp(Bay{Configured: true, Present: true}, 46), c, DiskWarm},

		// Thresholds.
		{"just below WARM", withTemp(online, 44.9), c, DiskOK},
		{"just below HOT", withTemp(online, 49.9), c, DiskWarm},
		{"unknown temperature is neither WARM nor HOT", Bay{Configured: true, Present: true, ZFS: ZFSOnline, TempCelsius: 90}, c, DiskOK},
		{"Fahrenheit: 45 °C is 113 °F", withTemp(online, 45), f, DiskWarm},
		{"Fahrenheit: 44 °C is 111.2 °F", withTemp(online, 44), f, DiskOK},
		{"Fahrenheit: 50 °C is 122 °F", withTemp(online, 50), f, DiskHot},
		{"Fahrenheit: 49.5 °C is 121.1 °F", withTemp(online, 49.5), f, DiskWarm},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := BayState(tc.bay, tc.t); got != tc.want {
				t.Errorf("BayState(%+v, %+v) = %v, want %v", tc.bay, tc.t, got, tc.want)
			}
		})
	}
}

func TestNetState(t *testing.T) {
	tests := []struct {
		up, listed int
		want       State
	}{
		// One interface is only ever DOWN or UP.
		{0, 1, NetDown},
		{1, 1, NetUp},

		{0, 2, NetDown},
		{1, 2, NetDegraded},
		{2, 2, NetUp},
		{2, 3, NetDegraded},
	}
	for _, tc := range tests {
		if got := NetState(tc.up, tc.listed); got != tc.want {
			t.Errorf("NetState(%d, %d) = %v, want %v", tc.up, tc.listed, got, tc.want)
		}
	}
}

func TestPowerState(t *testing.T) {
	tests := []struct {
		pools Pools
		want  State
	}{
		{Pools{Unhealthy: true}, PowerFault},
		{Pools{Resilvering: true}, PowerResilver},
		{Pools{Scrubbing: true}, PowerScrub},
		{Pools{}, PowerOK},
		{Pools{Unhealthy: true, Resilvering: true, Scrubbing: true}, PowerFault},
		{Pools{Resilvering: true, Scrubbing: true}, PowerResilver},
	}
	for _, tc := range tests {
		if got := PowerState(tc.pools); got != tc.want {
			t.Errorf("PowerState(%+v) = %v, want %v", tc.pools, got, tc.want)
		}
	}
}
