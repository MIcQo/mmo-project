package world

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"sort"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"mmo/server/internal/gamedata"
	"mmo/server/internal/persist"
)

// Registry owns the zones.
//
// It replaces the fixed `map[int]*Zone` that was built once in main and never
// mutated -- the roadmap's "one structural hole". Everything a warp needs sits
// here: a zone can be looked up by map id from any goroutine, and the set is a
// value the session layer holds rather than a literal it was handed at boot.
//
// The map of zones is written once, during Load, and only read afterwards, so
// it needs no lock. Runtime creation and teardown -- instanced dungeons keyed by
// party, channels -- is the next thing this type grows, and the reason it is a
// type at all rather than a map: those need a lock and a lifetime, and callers
// should already be going through a method.
type Registry struct {
	zones map[int]*Zone
	warps []gamedata.Warp
}

// LoadRegistry reads every map named by the content set, builds a zone for each
// and checks the warps against the collision maps.
//
// A map is a map because content references it: the set of zones is derived
// from spawns.yaml rather than from a list in main, so adding a field map is a
// content change and not a code change.
func LoadRegistry(dataDir string, data *gamedata.Store, wr *persist.Writer,
	pool *pgxpool.Pool, tick time.Duration, capacity int, groundTTL time.Duration) (*Registry, error) {

	set := data.Current()
	ids := mapIDsIn(set)
	if len(ids) == 0 {
		return nil, fmt.Errorf("no maps: spawns.yaml names none")
	}

	r := &Registry{zones: make(map[int]*Zone, len(ids)), warps: set.Warps}
	for _, id := range ids {
		path := filepath.Join(dataDir, "maps", fmt.Sprintf("map%02d.grid", id))
		coll, err := LoadCollisionMap(path)
		if err != nil {
			return nil, fmt.Errorf("map %d (run `make seed` to generate it): %w", id, err)
		}
		if coll.MapID != id {
			return nil, fmt.Errorf("%s declares map id %d, but content calls it %d",
				path, coll.MapID, id)
		}
		slog.Info("map loaded",
			"map", coll.MapID, "tiles", fmt.Sprintf("%dx%d", coll.Width, coll.Height),
			"spawn", fmt.Sprintf("%.0f,%.0f", coll.SpawnX, coll.SpawnY))
		r.zones[id] = NewZone(id, coll, data, wr, pool, tick, capacity, groundTTL)
	}

	if err := r.validateWarps(); err != nil {
		return nil, err
	}
	return r, nil
}

// mapIDsIn collects the map ids content refers to, sorted so boot order and
// therefore the log are stable.
func mapIDsIn(set *gamedata.Set) []int {
	seen := map[int]bool{}
	for _, sp := range set.Spawns {
		seen[sp.MapID] = true
	}
	for _, w := range set.Warps {
		seen[w.MapID] = true
		seen[w.TargetMap] = true
	}
	out := make([]int, 0, len(seen))
	for id := range seen {
		out = append(out, id)
	}
	sort.Ints(out)
	return out
}

// validateWarps checks the half gamedata cannot: that both ends of every warp
// exist and are somewhere a player can stand.
//
// A pad on a blocked tile can never be reached; a destination on one strands
// whoever arrives, and the relocate-on-enter rule in onEnter would silently
// teleport them to the map's spawn point instead, which looks like the warp
// went to the wrong place. Both are boot failures rather than surprises.
func (r *Registry) validateWarps() error {
	for _, w := range r.warps {
		from, ok := r.zones[w.MapID]
		if !ok {
			return fmt.Errorf("warp %s is on map %d, which has no zone", w.ID, w.MapID)
		}
		to, ok := r.zones[w.TargetMap]
		if !ok {
			return fmt.Errorf("warp %s targets map %d, which has no zone", w.ID, w.TargetMap)
		}
		if !from.coll.Walkable(w.X, w.Y) {
			return fmt.Errorf("warp %s stands on a blocked tile at (%.1f, %.1f) on map %d",
				w.ID, w.X, w.Y, w.MapID)
		}
		if !to.coll.Walkable(w.TargetX, w.TargetY) {
			return fmt.Errorf("warp %s lands on a blocked tile at (%.1f, %.1f) on map %d",
				w.ID, w.TargetX, w.TargetY, w.TargetMap)
		}
		// Landing inside the pad you would arrive on sends the player straight
		// back, which reads as the warp not working at all.
		for _, other := range r.warps {
			if other.MapID != w.TargetMap {
				continue
			}
			if dist2D(w.TargetX, w.TargetY, other.X, other.Y) <= other.Radius {
				return fmt.Errorf("warp %s lands inside warp %s, so it would bounce straight back",
					w.ID, other.ID)
			}
		}
	}
	return nil
}

// Get returns the zone for a map, or nil.
func (r *Registry) Get(mapID int) *Zone { return r.zones[mapID] }

// Has reports whether a map exists.
func (r *Registry) Has(mapID int) bool { _, ok := r.zones[mapID]; return ok }

// IDs lists the map ids, sorted.
func (r *Registry) IDs() []int {
	out := make([]int, 0, len(r.zones))
	for id := range r.zones {
		out = append(out, id)
	}
	sort.Ints(out)
	return out
}

// Boot restores persisted state for every zone before any of them start
// ticking, so no map is reachable in a half-loaded state.
func (r *Registry) Boot(ctx context.Context) error {
	for _, id := range r.IDs() {
		if err := r.zones[id].Boot(ctx); err != nil {
			return fmt.Errorf("map %d: %w", id, err)
		}
	}
	return nil
}

// Run starts every zone's tick loop and returns a channel closed once they have
// all stopped.
func (r *Registry) Run(ctx context.Context) <-chan struct{} {
	done := make(chan struct{})
	remaining := make(chan struct{}, len(r.zones))
	for _, id := range r.IDs() {
		z := r.zones[id]
		go func() {
			z.Run(ctx)
			remaining <- struct{}{}
		}()
	}
	go func() {
		for range len(r.zones) {
			<-remaining
		}
		close(done)
	}()
	return done
}
