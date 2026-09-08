package world

import (
	"testing"

	"mmo/server/internal/db"
)

func TestPhase18GridBoundingAndWrapping(t *testing.T) {
	e := &Entity{}

	// Test 1: 1x1 item fits anywhere in valid range
	if !e.CanFitItem(0, 1, 1, 0) {
		t.Fatal("expected slot 0 to fit 1x1 item")
	}
	if !e.CanFitItem(44, 1, 1, 0) {
		t.Fatal("expected slot 44 to fit 1x1 item")
	}
	if e.CanFitItem(-1, 1, 1, 0) {
		t.Fatal("negative slot must be refused")
	}
	if e.CanFitItem(db.TotalInventorySlots, 1, 1, 0) {
		t.Fatal("out of bounds slot must be refused")
	}

	// Test 2: Horizontal wrapping / page edge hanging
	// db.InventoryCols = 5 (columns 0, 1, 2, 3, 4).
	// Slot 4 is (page 0, row 0, col 4). A 2x3 item has width 2, so col 4 + 2 = 6 > 5. Must refuse!
	if e.CanFitItem(4, 2, 3, 0) {
		t.Fatal("2x3 item at col 4 must be refused because it hangs off the right edge")
	}
	// Slot 3 has col 3. col 3 + 2 = 5 <= 5. Fits horizontally!
	if !e.CanFitItem(3, 2, 3, 0) {
		t.Fatal("2x3 item at col 3 should fit horizontally in row 0")
	}

	// Test 3: Vertical overflow
	// db.InventoryRows = 9 (rows 0..8).
	// Row 7 + 3 = 10 > 9. Slot at row 7 is 7*5 = 35. Must refuse 2x3!
	if e.CanFitItem(35, 2, 3, 0) {
		t.Fatal("2x3 item at row 7 must be refused because row 7 + 3 > 9")
	}
	// Row 6 + 3 = 9 <= 9. Slot at row 6 is 6*5 = 30. Should fit vertically!
	if !e.CanFitItem(30, 2, 3, 0) {
		t.Fatal("2x3 item at row 6 col 0 should fit vertically")
	}
}

func TestPhase18GridMarkAndClear(t *testing.T) {
	e := &Entity{}

	// Place a 2x3 item at slot 0 (page 0, rows 0..2, cols 0..1)
	instID := int64(1001)
	if !e.CanFitItem(0, 2, 3, 0) {
		t.Fatal("expected 2x3 to fit at slot 0")
	}
	e.MarkGrid(0, 2, 3, instID)

	// Verify all 6 cells are marked
	for r := 0; r < 3; r++ {
		for c := 0; c < 2; c++ {
			if e.gridOcc[0][r][c] != instID {
				t.Fatalf("expected cell [%d][%d] to have instID %d, got %d", r, c, instID, e.gridOcc[0][r][c])
			}
		}
	}
	// Verify cell at row 0, col 2 is free
	if e.gridOcc[0][0][2] != 0 {
		t.Fatalf("expected cell [0][2] to be free, got %d", e.gridOcc[0][0][2])
	}

	// Another 1x1 cannot fit in any of the 6 occupied cells
	for r := 0; r < 3; r++ {
		for c := 0; c < 2; c++ {
			slot := PageRowColToSlot(0, r, c)
			if e.CanFitItem(slot, 1, 1, 0) {
				t.Fatalf("1x1 item should not fit in occupied slot %d (row %d, col %d)", slot, r, c)
			}
		}
	}

	// But can fit with ignoreInstID == instID
	if !e.CanFitItem(0, 2, 3, instID) {
		t.Fatal("item should fit over its own current space when ignored")
	}

	// Clear the 2x3 item
	e.ClearGrid(0, 2, 3)

	// Verify all 6 cells are zeroed
	for r := 0; r < 3; r++ {
		for c := 0; c < 2; c++ {
			if e.gridOcc[0][r][c] != 0 {
				t.Fatalf("expected cell [%d][%d] to be cleared, got %d", r, c, e.gridOcc[0][r][c])
			}
		}
	}

	// Slot 0 should fit 2x3 again
	if !e.CanFitItem(0, 2, 3, 0) {
		t.Fatal("expected slot 0 to fit 2x3 after clear")
	}
}

func TestPhase18FindFreeSlot(t *testing.T) {
	e := &Entity{}

	// Fill row 0 completely with 1x1 items
	for col := 0; col < db.InventoryCols; col++ {
		e.MarkGrid(col, 1, 1, int64(100+col))
	}

	// A 1x1 should find slot 5 (row 1, col 0)
	slot1x1, ok := e.FindFreeSlot(1, 1)
	if !ok || slot1x1 != 5 {
		t.Fatalf("expected 1x1 to find slot 5, got %d (ok=%v)", slot1x1, ok)
	}

	// A 2x3 should find slot 5 as well (since rows 1..3, cols 0..1 are free)
	slot2x3, ok := e.FindFreeSlot(2, 3)
	if !ok || slot2x3 != 5 {
		t.Fatalf("expected 2x3 to find slot 5, got %d (ok=%v)", slot2x3, ok)
	}

	// Block column 1 on row 2 (slot = 2*5 + 1 = 11)
	e.MarkGrid(11, 1, 1, 999)

	// A 2x3 starting at slot 5 would need (row 1,2,3; col 0,1). Cell (2,1) is occupied!
	// So 2x3 cannot start at slot 5. Can it start at slot 6?
	// Slot 6 is (row 1, col 1). Cell (2,1) is occupied, so it cannot start at 6 either.
	// Slot 7 is (row 1, col 2). Cols 2,3 in rows 1,2,3 are free!
	// So 2x3 should find slot 7!
	slot2x3Blocked, ok := e.FindFreeSlot(2, 3)
	if !ok || slot2x3Blocked != 7 {
		t.Fatalf("expected 2x3 to find slot 7, got %d (ok=%v)", slot2x3Blocked, ok)
	}
}
