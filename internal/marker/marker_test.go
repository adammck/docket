package marker

import (
	"testing"
)

func TestRegisterAndLookup(t *testing.T) {
	r := New()
	id := r.Register("unit")
	if id != 0 {
		t.Fatalf("first marker should be 0, got %d", id)
	}
	id2 := r.Register("slow")
	if id2 != 1 {
		t.Fatalf("second marker should be 1, got %d", id2)
	}
}

func TestRegisterIdempotent(t *testing.T) {
	r := New()
	id1 := r.Register("unit")
	id2 := r.Register("unit")
	if id1 != id2 {
		t.Fatalf("register should be idempotent, got %d and %d", id1, id2)
	}
}

func TestToBitmask(t *testing.T) {
	r := New()
	r.Register("unit")
	r.Register("slow")
	r.Register("integration")

	mask := r.ToBitmask([]string{"unit", "integration"})
	expected := uint64(1<<0 | 1<<2)
	if mask != expected {
		t.Fatalf("expected %b, got %b", expected, mask)
	}
}

func TestToBitmaskUnknown(t *testing.T) {
	r := New()
	r.Register("unit")

	mask := r.ToBitmask([]string{"unknown"})
	if mask != 0 {
		t.Fatalf("unknown markers should produce 0, got %b", mask)
	}
}

func TestEncode(t *testing.T) {
	r := New()
	r.Register("unit")
	r.Register("slow")

	mask := r.Encode([]string{"unit", "slow"})
	expected := uint64(1<<0 | 1<<1)
	if mask != expected {
		t.Fatalf("expected %b, got %b", expected, mask)
	}
}

func TestEncodeRegistersNew(t *testing.T) {
	r := New()
	mask := r.Encode([]string{"brand_new"})
	if mask != 1 {
		t.Fatalf("expected 1, got %b", mask)
	}
	if r.Names()[0] != "brand_new" {
		t.Fatal("Encode should register new markers")
	}
}

func TestNames(t *testing.T) {
	r := New()
	r.Register("a")
	r.Register("b")
	r.Register("c")

	names := r.Names()
	if len(names) != 3 || names[0] != "a" || names[1] != "b" || names[2] != "c" {
		t.Fatalf("unexpected names: %v", names)
	}
}

func TestNamesMutationSafe(t *testing.T) {
	r := New()
	r.Register("a")
	names := r.Names()
	names[0] = "modified"
	if r.Names()[0] != "a" {
		t.Fatal("Names should return a copy")
	}
}

func TestPanicOn64Markers(t *testing.T) {
	r := New()
	for i := 0; i < 64; i++ {
		r.Register(string(rune('A' + i)))
	}
	defer func() {
		if recover() == nil {
			t.Fatal("expected panic on 65th marker")
		}
	}()
	r.Register("overflow")
}

func TestRestoreFrom(t *testing.T) {
	r := New()
	r.RestoreFrom([]string{"x", "y", "z"})

	if len(r.Names()) != 3 {
		t.Fatalf("expected 3 markers, got %d", len(r.Names()))
	}
	mask := r.ToBitmask([]string{"z"})
	if mask != 1<<2 {
		t.Fatalf("expected bit 2, got %b", mask)
	}
}
