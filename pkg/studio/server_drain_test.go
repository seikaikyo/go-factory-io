package studio

import (
	"context"
	"errors"
	"testing"
	"time"
)

// startDemo starts the embedded simulator and connects the studio host to it.
func startDemo(t *testing.T, ctx context.Context) *Server {
	t.Helper()
	srv := NewServer(Config{SessionID: 1, SimulatorDemo: true}, nil)
	addr, err := srv.StartEquipment(ctx)
	if err != nil {
		t.Fatalf("start equipment: %v", err)
	}
	if err := srv.ConnectHost(ctx, addr); err != nil {
		srv.StopAll()
		t.Fatalf("connect host: %v", err)
	}
	return srv
}

// TestHostUnsolicitedMessagesAreDrained reproduces the 2026-11-29 finding:
// nothing read the S6F11 event reports the simulator sends the studio host,
// so they piled up in the host session's inbound queue and stayed in memory.
func TestHostUnsolicitedMessagesAreDrained(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	srv := startDemo(t, ctx)
	defer srv.StopAll()

	eqh := srv.equip.Handler()
	if err := eqh.Events().EnableEvent(100, true); err != nil {
		t.Fatal(err)
	}
	for i := uint32(1); i <= 5; i++ {
		// The studio host never answers S6F12; a short context lets each
		// send return once the report is on the wire.
		sendCtx, sendCancel := context.WithTimeout(ctx, 20*time.Millisecond)
		_ = eqh.SendEvent(sendCtx, i, 100)
		sendCancel()
	}
	// The equipment answers S1F1 after it has written the reports, and the
	// host reads in order, so every report has reached the host by now.
	if _, err := srv.host.AreYouThere(ctx); err != nil {
		t.Fatalf("S1F1: %v", err)
	}
	time.Sleep(200 * time.Millisecond)

	readCtx, readCancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer readCancel()
	msg, err := srv.host.ReceiveMessage(readCtx)
	if err == nil {
		t.Fatalf("S%dF%d still queued on the studio host; unsolicited messages are not drained",
			msg.Header.Stream, msg.Header.Function)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("ReceiveMessage: %v, want a deadline with an empty queue", err)
	}
}

func waitClosed(t *testing.T, done <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatalf("host drain goroutine still running after %s", what)
	}
}

// TestHostDrainStops checks that the drain goroutine ends with StopAll and
// when the host session closes on its own, so it never outlives the host.
func TestHostDrainStops(t *testing.T) {
	t.Run("StopAll", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		srv := startDemo(t, ctx)
		done := srv.drainDone
		if done == nil {
			t.Fatal("ConnectHost did not start the host drain")
		}
		srv.StopAll()
		waitClosed(t, done, "StopAll")
	})
	t.Run("session closed", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		srv := startDemo(t, ctx)
		defer srv.StopAll()
		srv.host.Close()
		waitClosed(t, srv.drainDone, "the host session closed")
	})
}
