//go:build windows

package desktop

import (
	"testing"
	"time"
)

func TestPCMRecorderStreams(t *testing.T) {
	r, err := startPCMRecorder()
	if err != nil {
		t.Skipf("no audio input device: %v", err)
	}
	ch := r.Stream()
	count := 0
	total := 0
	deadline := time.After(1200 * time.Millisecond)
loop:
	for {
		select {
		case b, ok := <-ch:
			if !ok {
				break loop
			}
			count++
			total += len(b)
		case <-deadline:
			break loop
		}
	}
	r.Close()
	ms := total / voiceBytesPerMs
	if count < 8 || ms < 800 {
		t.Fatalf("recorder delivered only %d chunks (~%d ms) in 1.2 s", count, ms)
	}
}
