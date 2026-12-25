package executor

import "testing"

func TestGVisorDetection(t *testing.T) {
	if isGVisorProcVersion("Linux version 6.8.0-45-generic (buildd@lcy02-amd64-033)") {
		t.Fatal("standard Linux kernel misidentified as gVisor")
	}
	if !isGVisorProcVersion("Linux version 4.4.0 #1 SMP Sun Jan 10 15:06:54 PST 2016\n") {
		t.Fatal("gVisor Sentry kernel banner was not detected")
	}
	if !isGVisorEnv(func(k string) string {
		if k == "RUNBOX_RUNTIME" {
			return "runsc"
		}
		return ""
	}) {
		t.Fatal("RUNBOX_RUNTIME=runsc was not detected")
	}
	if !isGVisorEnv(func(k string) string {
		if k == "RUNBOX_GVISOR" {
			return "true"
		}
		return ""
	}) {
		t.Fatal("RUNBOX_GVISOR=true was not detected")
	}
	if isGVisorEnv(func(string) string { return "" }) {
		t.Fatal("empty environment misidentified as gVisor")
	}
}
