package pkt

import "testing"

func TestPoolAndClone(t *testing.T) {
	pool := NewPool(64)
	b := pool.Get()
	if b == nil || len(b.B) != 64 || b.Len != 0 || b.Off != 0 {
		t.Fatalf("Get returned %+v", b)
	}
	if got := pool.Outstanding(); got != 1 {
		t.Fatalf("Outstanding = %d, want 1", got)
	}
	copy(b.WriteArea(), []byte("hello"))
	b.Len = 5
	b.Meta.IfIndex = 7
	if string(b.Bytes()) != "hello" || b.Cap() != 64 {
		t.Fatalf("Bytes/Cap = %q/%d", b.Bytes(), b.Cap())
	}

	clone := b.Clone(pool)
	if clone == b || string(clone.Bytes()) != "hello" || clone.Meta.IfIndex != 7 {
		t.Fatalf("Clone = %+v", clone)
	}
	if got := pool.Outstanding(); got != 2 {
		t.Fatalf("Outstanding after clone = %d, want 2", got)
	}
	clone.B[0] = 'H'
	if b.B[0] != 'h' {
		t.Fatal("clone shares backing storage")
	}

	pool.Put(b)
	pool.Put(clone)
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("Outstanding after Put = %d, want 0", got)
	}
}

func TestBufferView(t *testing.T) {
	b := &Buffer{B: make([]byte, 32), Off: 4, Len: 3}
	copy(b.B[4:7], []byte("abc"))
	if string(b.Bytes()) != "abc" {
		t.Fatalf("Bytes = %q", b.Bytes())
	}
	if len(b.WriteArea()) != 28 || b.Cap() != 28 {
		t.Fatalf("WriteArea/Cap = %d/%d", len(b.WriteArea()), b.Cap())
	}
	b.Reset()
	if b.Off != 0 || b.Len != 0 || b.Meta != (Meta{}) {
		t.Fatalf("Reset left %+v", b)
	}
}

func TestCloneWithoutPool(t *testing.T) {
	b := &Buffer{B: []byte("abcd"), Off: 1, Len: 2}
	c := b.Clone(nil)
	if string(c.Bytes()) != "bc" || c.Off != 0 || c.Len != 2 {
		t.Fatalf("Clone = %+v", c)
	}
}
