package world

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"mmo/server/internal/gamedata"
	"mmo/server/internal/persist"
)

type channelMapKey struct {
	channel int
	mapID   int
}

// Registry owns the zones.
//
// It supports multiple isolated channels for static maps (CH1, CH2, ...) and
// dynamic instanced dungeons created on demand and torn down when empty.
// Access to the zone map is synchronized by a RWMutex so instances can be
// safely registered and destroyed at runtime.
type Registry struct {
	mu           sync.RWMutex
	zones        map[int]*Zone
	channelMaps  map[channelMapKey]*Zone
	warps        []gamedata.Warp
	channels     int
	dataDir      string
	data         *gamedata.Store
	wr           *persist.Writer
	pool         *pgxpool.Pool
	tick         time.Duration
	capacity     int
	groundTTL    time.Duration
	nextInstance atomic.Int64
	warpOut      chan<- WarpRequest
	ctx          context.Context
}

// LoadRegistry reads every map named by the content set, builds zones for each
// channel, and checks the warps against the collision maps.
func LoadRegistry(dataDir string, data *gamedata.Store, wr *persist.Writer,
	pool *pgxpool.Pool, tick time.Duration, capacity int, groundTTL time.Duration) (*Registry, error) {

	set := data.Current()
	ids := mapIDsIn(set)
	if len(ids) == 0 {
		return nil, fmt.Errorf("no maps: spawns.yaml names none")
	}

	channels := 2
	if env := os.Getenv("MMO_CHANNELS"); env != "" {
		if n, err := strconv.Atoi(env); err == nil && n >= 1 {
			channels = n
		}
	}

	r := &Registry{
		zones:       make(map[int]*Zone),
		channelMaps: make(map[channelMapKey]*Zone),
		warps:       set.Warps,
		channels:    channels,
		dataDir:     dataDir,
		data:        data,
		wr:          wr,
		pool:        pool,
		tick:        tick,
		capacity:    capacity,
		groundTTL:   groundTTL,
	}
	r.nextInstance.Store(10000)

	collMaps := make(map[int]*CollisionMap, len(ids))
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
		collMaps[id] = coll
	}

	for ch := 1; ch <= channels; ch++ {
		for _, id := range ids {
			coll := collMaps[id]
			zoneID := (ch-1)*1000 + id
			z := NewZone(id, coll, data, wr, pool, tick, capacity, groundTTL)
			z.ID = zoneID
			z.ChannelID = ch
			r.zones[zoneID] = z
			r.channelMaps[channelMapKey{channel: ch, mapID: id}] = z
		}
	}

	if err := r.validateWarps(); err != nil {
		return nil, err
	}
	if err := r.validateDungeons(set); err != nil {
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
	for _, d := range set.Dungeons {
		seen[d.TemplateMap] = true
		seen[d.FallbackMap] = true
	}
	out := make([]int, 0, len(seen))
	for id := range seen {
		out = append(out, id)
	}
	sort.Ints(out)
	return out
}

func (r *Registry) validateDungeons(set *gamedata.Set) error {
	for _, d := range set.Dungeons {
		if _, ok := r.channelMaps[channelMapKey{channel: 1, mapID: d.TemplateMap}]; !ok {
			return fmt.Errorf("dungeon %d (%s): template_map %d has no static zone", d.Vnum, d.Name, d.TemplateMap)
		}
		fallbackZone, ok := r.channelMaps[channelMapKey{channel: 1, mapID: d.FallbackMap}]
		if !ok {
			return fmt.Errorf("dungeon %d (%s): fallback_map %d has no static zone", d.Vnum, d.Name, d.FallbackMap)
		}
		if !fallbackZone.coll.Walkable(d.FallbackX, d.FallbackY) {
			return fmt.Errorf("dungeon %d (%s): fallback coords (%.1f, %.1f) on map %d land on a blocked tile",
				d.Vnum, d.Name, d.FallbackX, d.FallbackY, d.FallbackMap)
		}
	}
	return nil
}

func (r *Registry) validateWarps() error {
	for _, w := range r.warps {
		from, ok := r.channelMaps[channelMapKey{channel: 1, mapID: w.MapID}]
		if !ok {
			return fmt.Errorf("warp %s is on map %d, which has no zone", w.ID, w.MapID)
		}
		to, ok := r.channelMaps[channelMapKey{channel: 1, mapID: w.TargetMap}]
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

// SetWarpChannel sets the warp destination channel for all current and future zones.
func (r *Registry) SetWarpChannel(ch chan<- WarpRequest) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.warpOut = ch
	for _, z := range r.zones {
		z.SetWarpChannel(ch)
	}
}

// Get returns the zone for a zone ID, or nil.
func (r *Registry) Get(zoneID int) *Zone {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.zones[zoneID]
}

// GetChannelMap returns the static zone for a specific channel and map ID, or nil.
func (r *Registry) GetChannelMap(channel int, mapID int) *Zone {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.channelMaps[channelMapKey{channel: channel, mapID: mapID}]
}

// Has reports whether a zone exists.
func (r *Registry) Has(zoneID int) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	_, ok := r.zones[zoneID]
	return ok
}

// ChannelCount returns the number of active channels.
func (r *Registry) ChannelCount() int {
	return r.channels
}

// IDs lists all current zone ids, sorted.
func (r *Registry) IDs() []int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.idsLocked()
}

func (r *Registry) idsLocked() []int {
	out := make([]int, 0, len(r.zones))
	for id := range r.zones {
		out = append(out, id)
	}
	sort.Ints(out)
	return out
}

// Boot restores persisted state for every zone before any of them start ticking.
func (r *Registry) Boot(ctx context.Context) error {
	r.mu.Lock()
	r.ctx = ctx
	ids := r.idsLocked()
	r.mu.Unlock()

	for _, id := range ids {
		z := r.Get(id)
		if z != nil {
			if err := z.Boot(ctx); err != nil {
				return fmt.Errorf("map %d: %w", id, err)
			}
		}
	}
	return nil
}

// Run starts every initial zone's tick loop and returns a channel closed once they have all stopped.
func (r *Registry) Run(ctx context.Context) <-chan struct{} {
	r.mu.Lock()
	r.ctx = ctx
	ids := r.idsLocked()
	r.mu.Unlock()

	done := make(chan struct{})
	var wg sync.WaitGroup
	for _, id := range ids {
		z := r.Get(id)
		if z != nil {
			wg.Add(1)
			go func(zone *Zone) {
				defer wg.Done()
				zone.Run(ctx)
			}(z)
		}
	}
	go func() {
		wg.Wait()
		close(done)
	}()
	return done
}

// CreateInstance dynamically creates and boots a private dungeon zone.
func (r *Registry) CreateInstance(templateMapID int, channel int, ownerID int64, fallbackMapID int, fallbackX, fallbackY float32) (*Zone, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	collPath := filepath.Join(r.dataDir, "maps", fmt.Sprintf("map%02d.grid", templateMapID))
	coll, err := LoadCollisionMap(collPath)
	if err != nil {
		return nil, fmt.Errorf("instance template map %d: %w", templateMapID, err)
	}

	instanceID := int(r.nextInstance.Add(1))
	z := NewZone(templateMapID, coll, r.data, r.wr, r.pool, r.tick, r.capacity, r.groundTTL)
	z.ID = instanceID
	z.ChannelID = channel
	z.IsInstance = true
	z.OwnerID = ownerID
	z.FallbackMap = fallbackMapID
	z.FallbackX = fallbackX
	z.FallbackY = fallbackY
	if r.warpOut != nil {
		z.SetWarpChannel(r.warpOut)
	}
	z.onTeardown = func(id int) {
		_ = r.DestroyInstance(id)
	}

	ctx := r.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	instCtx, instCancel := context.WithCancel(ctx)
	z.cancel = instCancel

	if err := z.Boot(instCtx); err != nil {
		instCancel()
		return nil, fmt.Errorf("boot instance %d: %w", instanceID, err)
	}

	r.zones[instanceID] = z
	go z.Run(instCtx)

	slog.Info("dynamic instance created", "instance_id", instanceID, "template_map", templateMapID, "owner", ownerID)
	return z, nil
}

// DestroyInstance cleans up and unregisters an instanced dungeon zone.
func (r *Registry) DestroyInstance(zoneID int) error {
	r.mu.Lock()
	z, ok := r.zones[zoneID]
	if !ok {
		r.mu.Unlock()
		return fmt.Errorf("zone %d not found", zoneID)
	}
	if !z.IsInstance {
		r.mu.Unlock()
		return fmt.Errorf("zone %d is not an instance", zoneID)
	}
	delete(r.zones, zoneID)
	cancel := z.cancel
	r.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	slog.Info("dynamic instance destroyed", "instance_id", zoneID)
	return nil
}
