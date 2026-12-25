package runner

import (
	"testing"
	"time"
)

func TestWatchStalls(t *testing.T) {
	stop := watchStalls(time.Millisecond, 5*time.Second)
	time.Sleep(20 * time.Millisecond)
	if d := stop(); d != 0 {
		t.Errorf("reported a stall of %v on a running machine", d)
	}
	stop = watchStalls(20*time.Millisecond, time.Millisecond) // every step counts as a stall
	time.Sleep(100 * time.Millisecond)
	if stop() == 0 {
		t.Error("missed a stall")
	}
}
