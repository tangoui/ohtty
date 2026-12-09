package window

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/ipc"
)

type resizeRecorder struct {
	paneStream
	sizes chan ipc.Grid
}

func (s resizeRecorder) Resize(size ipc.Grid) error {
	s.sizes <- size
	return nil
}

func (resizeRecorder) Close() error { return nil }

func TestPaneSourceCoalescesResizeAndCanFlushFinalGrid(t *testing.T) {
	for _, flush := range []bool{false, true} {
		source := newPaneSource(context.Background(), "pane")
		recorder := resizeRecorder{sizes: make(chan ipc.Grid, 20)}
		source.active = &recorder
		for columns := 80; columns <= 92; columns++ {
			if err := source.Resize(columns, 24, columns*7, 480); err != nil {
				t.Fatal(err)
			}
		}
		select {
		case size := <-recorder.sizes:
			t.Fatalf("resize sent while geometry was changing: %+v", size)
		default:
		}
		if flush {
			source.flushResize()
		}
		select {
		case size := <-recorder.sizes:
			if size.Cols != 92 {
				t.Fatalf("sent %+v instead of final grid", size)
			}
		case <-time.After(time.Second):
			t.Fatal("final grid did not arrive")
		}
		source.flushResize()
		select {
		case size := <-recorder.sizes:
			t.Fatalf("duplicate size after flush: %+v", size)
		default:
		}
		source.Close()
	}
}

func TestPaneSourceCloseUnblocksIO(t *testing.T) {
	source := newPaneSource(t.Context(), "pane")
	defer source.Close()
	errs := make(chan error, 1)
	go func() {
		_, err := source.next()
		errs <- err
	}()
	if _, err := source.Write([]byte("input")); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatal(err)
	}
	if err := source.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-errs:
		if !errors.Is(err, io.EOF) {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("closing a disconnected terminal left a reader blocked")
	}
}
