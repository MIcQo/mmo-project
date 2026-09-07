package db

import (
	"context"
	"testing"
)

func TestSkillsLifecycleAndPoints(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	ch := newTestCharacter(t, pool, "skills")

	// Initially no skills, job 0, skill_points 0
	skills, err := LoadCharacterSkills(ctx, pool, ch.ID)
	if err != nil {
		t.Fatalf("load skills: %v", err)
	}
	if len(skills) != 0 {
		t.Fatalf("expected 0 skills, got %d", len(skills))
	}

	// Choose Job 1 (Warrior Body) with initial skills [1, 2, 3, 4, 5]
	initialVnums := []int{1, 2, 3, 4, 5}
	if err := SetCharacterJob(ctx, pool, ch.ID, 1, initialVnums); err != nil {
		t.Fatalf("set job: %v", err)
	}

	// Verify job chosen and skills initialized at level 0
	reloaded := reload(t, pool, ch)
	if reloaded.Job != 1 {
		t.Fatalf("job = %d, want 1", reloaded.Job)
	}

	skills, err = LoadCharacterSkills(ctx, pool, ch.ID)
	if err != nil {
		t.Fatalf("load skills: %v", err)
	}
	if len(skills) != len(initialVnums) {
		t.Fatalf("expected %d skills, got %d", len(initialVnums), len(skills))
	}
	for _, s := range skills {
		if s.Level != 0 || s.Mastery != 0 {
			t.Fatalf("skill %d has level=%d, mastery=%d, want 0, 0", s.SkillVnum, s.Level, s.Mastery)
		}
	}

	// Trying to choose job again should be refused
	if err := SetCharacterJob(ctx, pool, ch.ID, 2, []int{16, 17}); err != ErrJobAlreadySet {
		t.Fatalf("expected ErrJobAlreadySet, got %v", err)
	}

	// Allocating point with 0 skill_points should fail
	if _, err := AllocSkillPoint(ctx, pool, ch.ID, 1, 1, 0); err != ErrNoSkillPoints {
		t.Fatalf("expected ErrNoSkillPoints, got %v", err)
	}

	// Grant 2 skill points
	if _, err := pool.Exec(ctx, `UPDATE characters SET skill_points = 2 WHERE id = $1`, ch.ID); err != nil {
		t.Fatalf("grant skill points: %v", err)
	}

	// Allocate point to skill 1 (level 0 -> 1)
	remain, err := AllocSkillPoint(ctx, pool, ch.ID, 1, 1, 0)
	if err != nil {
		t.Fatalf("alloc skill point: %v", err)
	}
	if remain != 1 {
		t.Fatalf("remaining points = %d, want 1", remain)
	}

	skills, err = LoadCharacterSkills(ctx, pool, ch.ID)
	if err != nil {
		t.Fatalf("load skills: %v", err)
	}
	var skill1Found bool
	for _, s := range skills {
		if s.SkillVnum == 1 {
			skill1Found = true
			if s.Level != 1 {
				t.Fatalf("skill 1 level = %d, want 1", s.Level)
			}
		}
	}
	if !skill1Found {
		t.Fatalf("skill 1 not found in loaded skills")
	}

	// Allocate second point to advance to Master 1
	remain, err = AllocSkillPoint(ctx, pool, ch.ID, 1, 1, 1)
	if err != nil {
		t.Fatalf("alloc master point: %v", err)
	}
	if remain != 0 {
		t.Fatalf("remaining points = %d, want 0", remain)
	}

	skills, err = LoadCharacterSkills(ctx, pool, ch.ID)
	if err != nil {
		t.Fatalf("load skills: %v", err)
	}
	for _, s := range skills {
		if s.SkillVnum == 1 {
			if s.Level != 1 || s.Mastery != 1 {
				t.Fatalf("skill 1 level=%d mastery=%d, want 1, 1 (Master 1)", s.Level, s.Mastery)
			}
		}
	}
}
