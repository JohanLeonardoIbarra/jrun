package launch

import (
	"testing"
	"time"
)

func TestExitCodes(t *testing.T) {
	for script, want := range map[string]int{"exit 0": 0, "exit 7": 7, "kill -TERM $$": 143} {
		p, err := Start("/bin/sh", []string{"-c", script}, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		<-p.Done()
		if p.Code() != want {
			t.Errorf("%q = %d, want %d", script, p.Code(), want)
		}
	}
}

func TestStopKillsAfterTimeout(t *testing.T) {
	p, err := Start("/bin/sh", []string{"-c", "trap '' TERM; while :; do sleep 0.05; done"}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	p.Stop(200 * time.Millisecond)
	if p.Code() != 137 {
		t.Errorf("code = %d, want 137", p.Code())
	}
}
