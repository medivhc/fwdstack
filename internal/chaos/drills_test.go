package chaos

import (
	"errors"
	"io"
	"testing"
	"time"
)

func TestChaosDrills(t *testing.T) {
	results := RunAll(Options{WorkDir: t.TempDir()})
	if len(results) != 3 {
		t.Fatalf("drills = %d, want 3", len(results))
	}
	for _, result := range results {
		result := result
		t.Run(result.Name, func(t *testing.T) {
			if !result.OK() {
				t.Fatalf("%s\n%s", result.FirstError(), result.String())
			}
			t.Log(result.String())
		})
	}
}

func TestLinkDisconnectContract(t *testing.T) {
	clock := NewClock(10)
	link := NewLink("test0", 1500, clock.Now)
	defer link.Close()

	if _, err := link.Write([][]byte{[]byte("one")}, 0); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if _, err := link.Read([][]byte{make([]byte, 16)}, []int{0}, 0); err != nil {
		t.Fatalf("Read: %v", err)
	}
	link.Disconnect()
	if _, err := link.Read([][]byte{make([]byte, 16)}, []int{0}, 0); !errors.Is(err, io.EOF) {
		t.Fatalf("Read while down = %v, want io.EOF", err)
	}
	if _, err := link.Write([][]byte{[]byte("two")}, 0); !errors.Is(err, ErrLinkDown) {
		t.Fatalf("Write while down = %v, want ErrLinkDown", err)
	}
	link.Reconnect()
	if _, err := link.Write([][]byte{[]byte("three")}, 0); err != nil {
		t.Fatalf("Write after reconnect: %v", err)
	}
}

func TestLinkJitterIsDeterministicAndLossless(t *testing.T) {
	clock := NewClock(0)
	link := NewLink("test1", 1500, clock.Now)
	defer link.Close()
	link.SetJitter(func(seq uint64) time.Duration {
		if seq%2 == 0 {
			return 5 * time.Millisecond
		}
		return 0
	})
	for i := 0; i < 10; i++ {
		if _, err := link.Write([][]byte{[]byte{byte(i)}}, 0); err != nil {
			t.Fatalf("Write %d: %v", i, err)
		}
	}
	buf := make([]byte, 8)
	for steps := 0; steps < 20 && link.Delivered() < 10; steps++ {
		clock.Advance(time.Millisecond)
		for {
			n, err := link.Read([][]byte{buf}, []int{0}, 0)
			if err != nil {
				t.Fatalf("Read: %v", err)
			}
			if n == 0 {
				break
			}
		}
	}
	if link.Delivered() != 10 || link.Dropped() != 0 {
		t.Fatalf("delivered=%d dropped=%d", link.Delivered(), link.Dropped())
	}
	if link.Reordered() == 0 {
		t.Fatal("jitter schedule produced no reordering")
	}
}

func TestLinkRejectsInvalidBuffers(t *testing.T) {
	link := NewLink("test2", 1500, nil)
	defer link.Close()
	if _, err := link.Write([][]byte{[]byte("x")}, 2); err == nil {
		t.Fatal("Write accepted out-of-range offset")
	}
	if _, err := link.Read([][]byte{make([]byte, 4)}, nil, 0); err == nil {
		t.Fatal("Read accepted missing sizes")
	}
	if _, err := link.Read([][]byte{make([]byte, 4)}, []int{0}, 10); err == nil {
		t.Fatal("Read accepted out-of-range offset")
	}
}

func TestLinkCloseIsIdempotentAndDropsPending(t *testing.T) {
	link := NewLink("test3", 1500, func() int64 { return 0 })
	if _, err := link.Write([][]byte{[]byte("pending")}, 0); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if err := link.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := link.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if link.Dropped() != 1 {
		t.Fatalf("Dropped = %d, want 1", link.Dropped())
	}
	if _, err := link.Read([][]byte{make([]byte, 4)}, []int{0}, 0); err == nil {
		t.Fatal("Read after Close succeeded")
	}
}
