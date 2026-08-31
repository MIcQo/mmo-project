package world

import "testing"

func TestSlabRecyclingInvalidatesOldIDs(t *testing.T) {
	s := NewSlab(4)
	a := s.Alloc()
	if a == nil {
		t.Fatal("Alloc returned nil on an empty slab")
	}
	oldID := a.ID

	s.Free(oldID)
	if s.Get(oldID) != nil {
		t.Fatal("freed entity is still resolvable")
	}

	b := s.Alloc()
	if b.ID == oldID {
		t.Fatal("recycled slot reused the same EntityID; a stale reference would alias it")
	}
	if b.ID.Index() != oldID.Index() {
		t.Fatalf("expected the same slab index to be reused, got %d then %d", oldID.Index(), b.ID.Index())
	}
	if s.Get(oldID) != nil {
		t.Fatal("stale ID resolves to the entity now occupying the slot")
	}
	if s.Get(b.ID) == nil {
		t.Fatal("fresh ID does not resolve")
	}
}

// EntityID zero doubles as the "no entity" sentinel, so no live entity may ever
// carry it.
func TestSlabNeverIssuesTheZeroID(t *testing.T) {
	s := NewSlab(4)
	for i := 0; i < 3; i++ {
		e := s.Alloc()
		if e == nil {
			t.Fatalf("Alloc %d returned nil", i)
		}
		if e.ID == 0 {
			t.Fatal("slab handed out EntityID 0, which aliases the no-entity sentinel")
		}
	}
}

func TestSlabExhaustionReturnsNil(t *testing.T) {
	s := NewSlab(3)
	if s.Alloc() == nil || s.Alloc() == nil {
		t.Fatal("slab refused to fill to capacity")
	}
	if s.Alloc() != nil {
		t.Fatal("slab grew past its capacity instead of reporting full")
	}
	if s.Live() != 2 {
		t.Fatalf("live = %d, want 2", s.Live())
	}
}

// Generations occupy 12 bits and must wrap cleanly. Without masking, the 4097th
// recycle of a slot overflows into the index bits and the ID starts resolving
// to a different slot entirely.
func TestSlabSurvivesGenerationWraparound(t *testing.T) {
	s := NewSlab(2) // index 0 is reserved, so every Alloc reuses index 1
	for i := 0; i < 5000; i++ {
		e := s.Alloc()
		if e == nil {
			t.Fatalf("Alloc failed on iteration %d", i)
		}
		if e.ID == 0 {
			t.Fatalf("iteration %d produced the zero EntityID", i)
		}
		if e.ID.Index() != 1 {
			t.Fatalf("iteration %d: index drifted to %d, want 1 -- generation overflowed into the index bits",
				i, e.ID.Index())
		}
		if s.Get(e.ID) == nil {
			t.Fatalf("iteration %d: freshly allocated ID does not resolve", i)
		}
		s.Free(e.ID)
	}
}

func TestSlabRejectsUnaddressableCapacity(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("NewSlab accepted a capacity larger than the ID layout can address")
		}
	}()
	NewSlab(MaxEntities + 1)
}

func TestGridNeighbourhoodClampsAtEdges(t *testing.T) {
	g := NewGrid(64, 64, 1.0) // 8x8 cells
	corner := g.CellAt(0, 0)
	if got := len(g.Neighbourhood(corner, nil)); got != 4 {
		t.Fatalf("corner neighbourhood has %d cells, want 4", got)
	}
	middle := g.CellAt(32, 32)
	if got := len(g.Neighbourhood(middle, nil)); got != 9 {
		t.Fatalf("interior neighbourhood has %d cells, want 9", got)
	}
}

func TestGridAddRemoveAndVisit(t *testing.T) {
	g := NewGrid(64, 64, 1.0)
	cell := g.CellAt(10, 10)
	ids := []EntityID{makeEntityID(1, 0), makeEntityID(2, 0), makeEntityID(3, 0)}
	for _, id := range ids {
		g.Add(cell, id)
	}
	g.Remove(cell, ids[1])

	var seen []EntityID
	g.ForEach([]int{cell}, func(id EntityID) { seen = append(seen, id) })
	if len(seen) != 2 {
		t.Fatalf("cell holds %d entities after one removal, want 2", len(seen))
	}
	for _, id := range seen {
		if id == ids[1] {
			t.Fatal("removed entity is still in the cell")
		}
	}
}

func TestCollisionMapTreatsOutOfBoundsAsBlocked(t *testing.T) {
	m := NewCollisionMap(1, 16, 16, 1.0, 8, 8)
	if m.Walkable(-1, 8) || m.Walkable(8, 100) {
		t.Fatal("positions outside the map are walkable")
	}
	if !m.Walkable(8, 8) {
		t.Fatal("an unmarked interior tile is not walkable")
	}
	m.SetAttr(8, 8, AttrBlocked)
	if m.Walkable(8.5, 8.5) {
		t.Fatal("a blocked tile is still walkable")
	}
}
