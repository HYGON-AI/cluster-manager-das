package types

import (
	"testing"
	"time"
)

func TestGenerationBarrierLinearizesSwitch(t *testing.T) {
	barrier := NewGenerationBarrier()
	if err := barrier.Switch("old", func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	release, ok := barrier.Acquire("old")
	if !ok {
		t.Fatal("old generation could not acquire initial lease")
	}
	done := make(chan error, 1)
	go func() {
		done <- barrier.Switch("new", func() error { return nil })
	}()
	select {
	case <-done:
		t.Fatal("generation switched while old exporter lease was active")
	case <-time.After(50 * time.Millisecond):
	}
	release()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("generation switch did not complete after old lease drained")
	}
	if _, ok := barrier.Acquire("old"); ok {
		t.Fatal("old generation reacquired after activation")
	}
	releaseNew, ok := barrier.Acquire("new")
	if !ok {
		t.Fatal("new generation did not become current")
	}
	releaseNew()
}
