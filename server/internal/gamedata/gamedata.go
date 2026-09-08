// Package gamedata loads item, mob, drop, spawn, level and class definitions
// from YAML.
//
// The loaded set is immutable and published behind an atomic pointer, so a
// SIGHUP reload swaps in a whole new set without locking any reader. A zone
// actor reading definitions during a tick can never observe a half-applied
// reload.
package gamedata

import (
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"sync/atomic"

	"gopkg.in/yaml.v3"
)

// MaxItemWidth is the widest an item may be, and it is the inventory's column
// count. It is duplicated here rather than imported because this package loads
// YAML and has no business importing the database layer; world/entity.go
// asserts at compile time that the two agree.
const MaxItemWidth = 5

// ItemBonus is an innate or socket/affix attribute modification on an item.
type ItemBonus struct {
	Type  uint8 `yaml:"type"`
	Value int   `yaml:"value"`
}

// Canonical Metin2 Apply / Bonus types (Phase 17).
const (
	ApplyMaxHP                   uint8 = 1
	ApplyMaxSP                   uint8 = 2
	ApplyINT                     uint8 = 4
	ApplySTR                     uint8 = 5
	ApplyDEX                     uint8 = 6
	ApplyAttackSpeed             uint8 = 7
	ApplyMovingSpeed             uint8 = 8
	ApplyCastingSpeed            uint8 = 9
	ApplyCriticalChance          uint8 = 15
	ApplyPiercingChance          uint8 = 16
	ApplyStrongAgainstHalfHumans uint8 = 17
	ApplyStrongAgainstAnimals    uint8 = 18
	ApplyStrongAgainstOrcs       uint8 = 19
	ApplyStrongAgainstMystics    uint8 = 20
	ApplyStrongAgainstUndead     uint8 = 21
	ApplyStrongAgainstDevils     uint8 = 22
	ApplyBlockChance             uint8 = 27
	ApplyDodgeChance             uint8 = 28
	ApplyStrongAgainstMonsters   uint8 = 43
	ApplyStrongAgainstMetin      uint8 = 44
	ApplyDefense                 uint8 = 54
	ApplyEnchantFire             uint8 = 56
	ApplyEnchantIce              uint8 = 57
	ApplyEnchantLightning        uint8 = 58
	ApplyEnchantWind             uint8 = 59
	ApplyEnchantEarth            uint8 = 60
	ApplyEnchantDarkness         uint8 = 61
	ApplyResistFire              uint8 = 62
	ApplyResistIce               uint8 = 63
	ApplyResistLightning         uint8 = 64
	ApplyResistWind              uint8 = 65
	ApplyResistEarth             uint8 = 66
	ApplyResistDarkness          uint8 = 67
	ApplyStrongAgainstDesert     uint8 = 80
	ApplyStrongAgainstInsects    uint8 = 81
	ApplyStrongAgainstZodiac     uint8 = 82
)

type Item struct {
	Vnum          int         `yaml:"vnum"`
	Name          string      `yaml:"name"`
	Type          string      `yaml:"type"`
	Stackable     bool        `yaml:"stackable"`
	AttackMin     int         `yaml:"attack_min"`
	AttackMax     int         `yaml:"attack_max"`
	Defense       int         `yaml:"defense"`
	Heal          int         `yaml:"heal"`
	WeaponType    string      `yaml:"weapon_type"`
	EquipSlot     string      `yaml:"equip_slot"`
	Width         int         `yaml:"width"`
	Height        int         `yaml:"height"`
	MinLevel      int         `yaml:"min_level"`
	BuyPrice      int         `yaml:"buy_price"`
	SellPrice     int         `yaml:"sell_price"`
	RefineVnum    int         `yaml:"refine_vnum"`
	AlignmentGain int         `yaml:"alignment_gain"`
	Bonuses       []ItemBonus `yaml:"bonuses"`
}

type ShopItem struct {
	Vnum  int `yaml:"vnum"`
	Price int `yaml:"price"`
}

type TeleportDest struct {
	Name      string  `yaml:"name"`
	TargetMap int     `yaml:"target_map"`
	TargetX   float32 `yaml:"target_x"`
	TargetY   float32 `yaml:"target_y"`
	MinLevel  int     `yaml:"min_level"`
	Price     int     `yaml:"price"`
}

type Map struct {
	ID       int    `yaml:"id"`
	Name     string `yaml:"name"`
	Empire   int    `yaml:"empire"`
	MinLevel int    `yaml:"min_level"`
}

type NPC struct {
	Vnum           int            `yaml:"vnum"`
	Name           string         `yaml:"name"`
	Type           string         `yaml:"type"` // shop, blacksmith, storage, teleporter, quest, stable_boy, skill_teacher
	TeachingClass  int            `yaml:"teaching_class"`
	TeachingSubJob int            `yaml:"teaching_sub_job"`
	ShopItems      []ShopItem     `yaml:"shop_items"`
	Destinations   []TeleportDest `yaml:"destinations"`
}

type DropEntry struct {
	Vnum   int `yaml:"vnum"`
	Chance int `yaml:"chance"`
	Min    int `yaml:"min"`
	Max    int `yaml:"max"`
}

type DropTable struct {
	ID      string      `yaml:"id"`
	Entries []DropEntry `yaml:"entries"`
}

// Mob ranks decide whether a mob hunts on its own. An ordinary mob is passive
// until something hits it; cursed and boss mobs aggro on sight. An omitted rank
// is normal, so ordinary content needs no `rank:` line at all.
//
// A metin stone is the exception to all of it: it never moves, never hunts and
// never retaliates. Hitting one summons a wave instead, which is why it is a
// rank here rather than a content type of its own -- its HP, defence, exp and
// drop table are a mob's, and only its behaviour differs.
const (
	RankNormal = "normal"
	RankCursed = "cursed"
	RankBoss   = "boss"
	RankMetin  = "metin"
)

// MaxWaveCount bounds one wave, so a stray zero in content cannot summon a
// crowd large enough to exhaust the entity slab.
const MaxWaveCount = 8

// MetinWave is one rung of a stone's wave schedule: the first hit that takes the
// stone to AtHPPct percent of its maximum or below summons Count of MobVnum
// around it, already chasing whoever swung.
type MetinWave struct {
	AtHPPct int `yaml:"at_hp_pct"`
	MobVnum int `yaml:"mob_vnum"`
	Count   int `yaml:"count"`
}

type Mob struct {
	Vnum          int     `yaml:"vnum"`
	Name          string  `yaml:"name"`
	Level         int     `yaml:"level"`
	Type          string  `yaml:"type"`
	Rank          string  `yaml:"rank"`
	MaxHP         int     `yaml:"max_hp"`
	AttackMin     int     `yaml:"attack_min"`
	AttackMax     int     `yaml:"attack_max"`
	Defense       int     `yaml:"defense"`
	MoveSpeed     float32 `yaml:"move_speed"`
	AttackRange   float32 `yaml:"attack_range"`
	AttackSpeedMs int     `yaml:"attack_speed_ms"`
	AggroRange    float32 `yaml:"aggro_range"`
	ChaseRange    float32 `yaml:"chase_range"`
	RespawnSec    int     `yaml:"respawn_sec"`
	Exp           int     `yaml:"exp"`
	WeaponType    string  `yaml:"weapon_type"`
	DropTable     string  `yaml:"drop_table"`
	YangMin       int     `yaml:"yang_min"`
	YangMax       int     `yaml:"yang_max"`

	// Waves is the summon schedule of a metin stone, ordered by descending
	// at_hp_pct. Empty and unused for every other rank; validate refuses a
	// non-metin that carries one, so a schedule can never be silently ignored.
	Waves []MetinWave `yaml:"waves"`
}

// Aggressive reports whether this mob picks its own fights. It is the only
// thing that decides proximity aggro; every rank retaliates when hit.
func (m *Mob) Aggressive() bool {
	return m.Rank == RankCursed || m.Rank == RankBoss
}

type Region struct {
	MinX float32 `yaml:"min_x"`
	MinY float32 `yaml:"min_y"`
	MaxX float32 `yaml:"max_x"`
	MaxY float32 `yaml:"max_y"`
}

type Spawn struct {
	MapID      int    `yaml:"map_id"`
	MobVnum    int    `yaml:"mob_vnum"`
	Count      int    `yaml:"count"`
	RespawnSec int    `yaml:"respawn_sec"`
	Region     Region `yaml:"region"`
}

// Warp is one portal: standing inside a circle on one map puts you at a fixed
// point on another. Metin2's maps are joined by exactly this -- a pad you walk
// onto, not a menu -- and teleporter NPCs (Phase 4e) are the same content read
// from a dialog instead of from a footstep.
//
// Radius rather than a tile so a player cannot slip between two tiles at speed,
// and so the pad has a size the client can draw.
type Warp struct {
	ID        string  `yaml:"id"`
	MapID     int     `yaml:"map_id"`
	X         float32 `yaml:"x"`
	Y         float32 `yaml:"y"`
	Radius    float32 `yaml:"radius"`
	TargetMap int     `yaml:"target_map"`
	TargetX   float32 `yaml:"target_x"`
	TargetY   float32 `yaml:"target_y"`
	// MinLevel gates the far side. Metin2 gates its maps by level, and without
	// it a level-1 character walks into a field that kills them on arrival.
	MinLevel int `yaml:"min_level"`
}

// Skill represents a player combat or utility ability defined in skills.yaml.
type Skill struct {
	Vnum            int     `yaml:"vnum"`
	Name            string  `yaml:"name"`
	ClassID         int     `yaml:"class_id"`
	TreeID          int     `yaml:"tree_id"`
	Type            string  `yaml:"type"` // target, self_aoe, aoe, buff
	BaseSP          int     `yaml:"base_sp"`
	SPPerLevel      int     `yaml:"sp_per_level"`
	CooldownMs      int     `yaml:"cooldown_ms"`
	Range           float32 `yaml:"range"`
	Radius          float32 `yaml:"radius"`
	BaseDamage      int     `yaml:"base_damage"`
	DamagePerLevel  int     `yaml:"damage_per_level"`
	StatScaling     string  `yaml:"stat_scaling"` // st, ht, dx, iq
	ScalingMult     float32 `yaml:"scaling_mult"`
	BuffDurationSec int     `yaml:"buff_duration_sec"`
	BuffStat        string  `yaml:"buff_stat"`
	BuffValue       int     `yaml:"buff_value"`
}

func (s *Skill) SPCost(level int) int {
	if level <= 1 {
		return s.BaseSP
	}
	return s.BaseSP + (level-1)*s.SPPerLevel
}

func (s *Skill) CalcDamage(level, statVal int) int {
	dmg := s.BaseDamage
	if level > 1 {
		dmg += (level - 1) * s.DamagePerLevel
	}
	dmg += int(float32(statVal) * s.ScalingMult)
	return dmg
}

// ClassCount is how many player classes there are. It mirrors
// world.PlayerAppearanceCount / 2: the eight player models are ordered
// class-major, so a class is appearance / 2. world.TestMirroredConstantsAgree
// pins the two together.
const ClassCount = 4

// Level is one row of levels.yaml: the EXP a character at this level needs to
// reach the next. The last row is the cap and its Exp is ignored.
type Level struct {
	Level int   `yaml:"level"`
	Exp   int64 `yaml:"exp"`
}

// StatWeights is an integer-weighted sum over the four status points, divided
// by Div. Integer weights keep every derived stat exact and reproducible.
type StatWeights struct {
	ST  int `yaml:"st"`
	HT  int `yaml:"ht"`
	DX  int `yaml:"dx"`
	IQ  int `yaml:"iq"`
	Div int `yaml:"div"`
}

// SkillTree is one specialization tree of a class (e.g. Body, Mental).
type SkillTree struct {
	ID   int    `yaml:"id"`
	Name string `yaml:"name"`
}

// Class is one row of classes.yaml: the starting status points and the
// coefficients world/stats.go derives HP, SP, attack and defence from.
type Class struct {
	ID         int         `yaml:"id"`
	Name       string      `yaml:"name"`
	Trees      []SkillTree `yaml:"trees"`
	ST         int         `yaml:"st"`
	HT         int         `yaml:"ht"`
	DX         int         `yaml:"dx"`
	IQ         int         `yaml:"iq"`
	BaseHP     int         `yaml:"base_hp"`
	BaseSP     int         `yaml:"base_sp"`
	HPPerHT    int         `yaml:"hp_per_ht"`
	SPPerIQ    int         `yaml:"sp_per_iq"`
	HPPerLevel int         `yaml:"hp_per_level"`
	SPPerLevel int         `yaml:"sp_per_level"`
	Attack     StatWeights `yaml:"attack"`
	Defense    StatWeights `yaml:"defense"`
}

// classesFile is the shape of classes.yaml.
type classesFile struct {
	StatusPointsPerLevel int     `yaml:"status_points_per_level"`
	MaxStat              int     `yaml:"max_stat"`
	Classes              []Class `yaml:"classes"`
}

// Dungeon represents an instanced dungeon template defined in dungeons.yaml.
type Dungeon struct {
	Vnum        int     `yaml:"vnum"`
	Name        string  `yaml:"name"`
	TemplateMap int     `yaml:"template_map"`
	MinLevel    int     `yaml:"min_level"`
	DurationSec int     `yaml:"duration_sec"`
	FallbackMap int     `yaml:"fallback_map"`
	FallbackX   float32 `yaml:"fallback_x"`
	FallbackY   float32 `yaml:"fallback_y"`
}

// Quest represents a player quest defined in quests.yaml.
type Quest struct {
	ID               int    `yaml:"id"`
	Name             string `yaml:"name"`
	Title            string `yaml:"title"`
	MinLevel         int    `yaml:"min_level"`
	StartNPC         int    `yaml:"start_npc"`
	EndNPC           int    `yaml:"end_npc"`
	Type             string `yaml:"type"` // dialog, kill, collect, deliver
	TargetVnum       int    `yaml:"target_vnum"`
	TargetCount      int    `yaml:"target_count"`
	RewardExp        int64  `yaml:"reward_exp"`
	RewardGold       int64  `yaml:"reward_gold"`
	RewardItemVnum   int    `yaml:"reward_item_vnum"`
	RewardItemCount  int    `yaml:"reward_item_count"`
	RewardHorseLevel int    `yaml:"reward_horse_level"`
	DialogStart      string `yaml:"dialog_start"`
	DialogProgress   string `yaml:"dialog_progress"`
	DialogEnd        string `yaml:"dialog_end"`
	DialogComplete   string `yaml:"dialog_complete"`
}

// Set is one immutable snapshot of all game content.
type Set struct {
	Items      map[int]*Item
	Mobs       map[int]*Mob
	NPCs       map[int]*NPC
	Maps       map[int]*Map
	DropTables map[string]*DropTable
	Spawns     []Spawn
	Warps      []Warp
	Skills     map[int]*Skill
	Dungeons   map[int]*Dungeon
	Quests     map[int]*Quest

	// Levels is indexed by level-1 and validated contiguous, so the last row
	// is the cap.
	Levels []Level
	// Classes holds exactly ClassCount entries with ids 0..ClassCount-1, in
	// file order; ClassByID does the lookup.
	Classes              []*Class
	StatusPointsPerLevel int
	MaxStatValue         int
}

// MaxLevel is the level cap: the last row of levels.yaml.
func (s *Set) MaxLevel() int { return len(s.Levels) }

// ExpToNext is what a character at level needs to reach level+1, or 0 at the
// cap and for any level the table does not know.
func (s *Set) ExpToNext(level int) int64 {
	if level < 1 || level >= s.MaxLevel() {
		return 0
	}
	return s.Levels[level-1].Exp
}

// ClassByID returns the class for a wire class index, or nil if there is none.
func (s *Set) ClassByID(id int) *Class {
	for _, c := range s.Classes {
		if c != nil && c.ID == id {
			return c
		}
	}
	return nil
}

// Skill returns the skill definition for a vnum, or nil.
func (s *Set) Skill(vnum int) *Skill {
	if s == nil || s.Skills == nil {
		return nil
	}
	return s.Skills[vnum]
}

// SkillsForClassTree returns skills for the given class (0..3) and tree (1..2).
func (s *Set) SkillsForClassTree(classID, treeID int) []*Skill {
	if s == nil || classID < 0 || classID >= ClassCount || treeID < 1 || treeID > 2 {
		return nil
	}
	var out []*Skill
	for _, sk := range s.Skills {
		if sk.ClassID == classID && sk.TreeID == treeID {
			out = append(out, sk)
		}
	}
	return out
}

// SkillsForJob returns skills matching the given job (1..8).
// Job 1 = class 0 tree 1, Job 2 = class 0 tree 2, etc.
func (s *Set) SkillsForJob(job int) []*Skill {
	if s == nil || job < 1 || job > ClassCount*2 {
		return nil
	}
	classID := (job - 1) / 2
	treeID := ((job - 1) % 2) + 1
	return s.SkillsForClassTree(classID, treeID)
}

// Dungeon returns the dungeon definition for a vnum, or nil.
func (s *Set) Dungeon(vnum int) *Dungeon {
	if s == nil || s.Dungeons == nil {
		return nil
	}
	return s.Dungeons[vnum]
}

// Store publishes the current Set. Readers call Current with no locking.
type Store struct {
	dir string
	cur atomic.Pointer[Set]
}

func NewStore(dir string) (*Store, error) {
	s := &Store{dir: dir}
	if err := s.Reload(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) Current() *Set { return s.cur.Load() }

// Reload parses every proto file and swaps the result in only if all of them
// are valid, so a typo in one file can never leave the server running on a
// partially-loaded content set.
func (s *Store) Reload() error {
	set, err := Load(s.dir)
	if err != nil {
		return err
	}
	s.cur.Store(set)
	return nil
}

func Load(dir string) (*Set, error) {
	var items []Item
	if err := readYAML(filepath.Join(dir, "items.yaml"), &items); err != nil {
		return nil, err
	}
	var mobs []Mob
	if err := readYAML(filepath.Join(dir, "mobs.yaml"), &mobs); err != nil {
		return nil, err
	}
	var npcs []NPC
	if err := readYAML(filepath.Join(dir, "npcs.yaml"), &npcs); err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	var tables []DropTable
	if err := readYAML(filepath.Join(dir, "drops.yaml"), &tables); err != nil {
		return nil, err
	}
	var spawns []Spawn
	if err := readYAML(filepath.Join(dir, "spawns.yaml"), &spawns); err != nil {
		return nil, err
	}
	var warps []Warp
	if err := readYAML(filepath.Join(dir, "warps.yaml"), &warps); err != nil {
		return nil, err
	}
	var levels []Level
	if err := readYAML(filepath.Join(dir, "levels.yaml"), &levels); err != nil {
		return nil, err
	}
	var classes classesFile
	if err := readYAML(filepath.Join(dir, "classes.yaml"), &classes); err != nil {
		return nil, err
	}
	var skills []Skill
	if err := readYAML(filepath.Join(dir, "skills.yaml"), &skills); err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	var dungeons []Dungeon
	if err := readYAML(filepath.Join(dir, "dungeons.yaml"), &dungeons); err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	var maps []Map
	if err := readYAML(filepath.Join(dir, "maps.yaml"), &maps); err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	var quests []Quest
	if err := readYAML(filepath.Join(dir, "quests.yaml"), &quests); err != nil && !os.IsNotExist(err) {
		return nil, err
	}

	set := &Set{
		Items:                make(map[int]*Item, len(items)),
		Mobs:                 make(map[int]*Mob, len(mobs)),
		NPCs:                 make(map[int]*NPC, len(npcs)),
		Maps:                 make(map[int]*Map, len(maps)),
		DropTables:           make(map[string]*DropTable, len(tables)),
		Spawns:               spawns,
		Warps:                warps,
		Skills:               make(map[int]*Skill, len(skills)),
		Dungeons:             make(map[int]*Dungeon, len(dungeons)),
		Quests:               make(map[int]*Quest, len(quests)),
		Levels:               levels,
		Classes:              make([]*Class, 0, len(classes.Classes)),
		StatusPointsPerLevel: classes.StatusPointsPerLevel,
		MaxStatValue:         classes.MaxStat,
	}
	for i := range classes.Classes {
		set.Classes = append(set.Classes, &classes.Classes[i])
	}
	for i := range npcs {
		if _, dup := set.NPCs[npcs[i].Vnum]; dup {
			return nil, fmt.Errorf("npcs.yaml: duplicate vnum %d", npcs[i].Vnum)
		}
		set.NPCs[npcs[i].Vnum] = &npcs[i]
	}
	for i := range items {
		if items[i].Width <= 0 {
			items[i].Width = 1
		}
		if items[i].Height <= 0 {
			items[i].Height = 1
		}
		if _, dup := set.Items[items[i].Vnum]; dup {
			return nil, fmt.Errorf("items.yaml: duplicate vnum %d", items[i].Vnum)
		}
		set.Items[items[i].Vnum] = &items[i]
	}
	for i := range tables {
		if _, dup := set.DropTables[tables[i].ID]; dup {
			return nil, fmt.Errorf("drops.yaml: duplicate table id %q", tables[i].ID)
		}
		set.DropTables[tables[i].ID] = &tables[i]
	}
	for i := range mobs {
		if _, dup := set.Mobs[mobs[i].Vnum]; dup {
			return nil, fmt.Errorf("mobs.yaml: duplicate vnum %d", mobs[i].Vnum)
		}
		// Normalise before validate, so an omitted rank is normal rather than
		// an empty string that Aggressive would have to special-case.
		if mobs[i].Rank == "" {
			mobs[i].Rank = RankNormal
		}
		set.Mobs[mobs[i].Vnum] = &mobs[i]
	}
	for i := range skills {
		if _, dup := set.Skills[skills[i].Vnum]; dup {
			return nil, fmt.Errorf("skills.yaml: duplicate vnum %d", skills[i].Vnum)
		}
		set.Skills[skills[i].Vnum] = &skills[i]
	}
	for i := range dungeons {
		if _, dup := set.Dungeons[dungeons[i].Vnum]; dup {
			return nil, fmt.Errorf("dungeons.yaml: duplicate vnum %d", dungeons[i].Vnum)
		}
		set.Dungeons[dungeons[i].Vnum] = &dungeons[i]
	}
	for i := range maps {
		if _, dup := set.Maps[maps[i].ID]; dup {
			return nil, fmt.Errorf("maps.yaml: duplicate id %d", maps[i].ID)
		}
		set.Maps[maps[i].ID] = &maps[i]
	}
	for i := range quests {
		if _, dup := set.Quests[quests[i].ID]; dup {
			return nil, fmt.Errorf("quests.yaml: duplicate id %d", quests[i].ID)
		}
		set.Quests[quests[i].ID] = &quests[i]
	}

	if err := set.validate(); err != nil {
		return nil, err
	}
	return set, nil
}

// MaxAggroRange mirrors world.GuaranteedVisionRadius. Proximity aggro scans the
// 3x3 area-of-interest neighbourhood, which only guarantees to contain entities
// within that radius; a larger aggro_range would fire or not depending on where
// in its cell the mob happened to stand. Content is refused at boot instead, the
// same way cmd/mapgen refuses an oversized safezone.
//
// world.TestMirroredConstantsAgree pins the two together.
const MaxAggroRange float32 = 8

// MaxSkillRadius mirrors world.GuaranteedVisionRadius. Invariant 3 mandates that
// no AoE skill reaches beyond the 3x3 AOI vision radius (8.0m).
const MaxSkillRadius float32 = 8

// KnownSkillTypes defines valid skill targeting paradigms.
var KnownSkillTypes = map[string]bool{
	"target":   true,
	"self_aoe": true,
	"aoe":      true,
	"buff":     true,
}

// KnownMobTypes defines the canonical Metin2 monster families.
var KnownMobTypes = map[string]bool{
	"Animal":      true,
	"Devil":       true,
	"Half-Human":  true,
	"Mystic":      true,
	"Orc":         true,
	"Undead":      true,
	"Desert":      true,
	"Insect":      true,
	"Zodiac":      true,
	"Metin Stone": true,
}

// KnownStatScaling defines status attributes that scale skills.
var KnownStatScaling = map[string]bool{
	"":   true,
	"st": true,
	"ht": true,
	"dx": true,
	"iq": true,
}

// KnownWeaponTypes mirrors the WeaponType constants in the world package. It
// lives here so a typo in content fails at boot rather than silently rendering
// every attack as a punch.
var KnownWeaponTypes = map[string]bool{
	"": true, "unarmed": true, "sword_1h": true, "dagger": true,
	"axe_2h": true, "staff": true, "crossbow": true, "bow": true,
}

var KnownEquipSlots = map[string]bool{
	"": true, "weapon": true, "armor": true, "helmet": true, "shield": true,
	"earring": true, "necklace": true, "bracelet": true, "shoes": true,
	"talisman": true, "gloves": true,
}

// validate catches dangling cross-references at load time rather than at the
// moment a mob dies with an unknown drop table.
func (s *Set) validate() error {
	for _, it := range s.Items {
		if it.Height <= 0 {
			it.Height = 1
		}
		if it.Height > 3 {
			return fmt.Errorf("item %d (%s): height %d must be 1..3", it.Vnum, it.Name, it.Height)
		}
		// Width is bounded by the grid it has to fit into, not by taste. An
		// item wider than a page can never satisfy CanFitItem's `col+width >
		// InventoryCols` test, so FindFreeSlot refuses every slot and the item
		// silently vanishes on every drop and every purchase. Caught at boot
		// because there is no later moment that reports it.
		if it.Width <= 0 {
			it.Width = 1
		}
		if it.Width > MaxItemWidth {
			return fmt.Errorf("item %d (%s): width %d must be 1..%d", it.Vnum, it.Name, it.Width, MaxItemWidth)
		}
		if !KnownEquipSlots[it.EquipSlot] {
			return fmt.Errorf("item %d (%s): unknown equip_slot %q", it.Vnum, it.Name, it.EquipSlot)
		}
		if !KnownWeaponTypes[it.WeaponType] {
			return fmt.Errorf("item %d (%s): unknown weapon_type %q", it.Vnum, it.Name, it.WeaponType)
		}
		if it.Type == "weapon" && it.WeaponType == "" {
			return fmt.Errorf("item %d (%s) is a weapon but has no weapon_type", it.Vnum, it.Name)
		}
	}
	for _, mp := range s.Maps {
		if mp.ID <= 0 {
			return fmt.Errorf("map id %d must be positive", mp.ID)
		}
		if mp.Name == "" {
			return fmt.Errorf("map %d must have a name", mp.ID)
		}
	}
	for _, npc := range s.NPCs {
		if npc.Vnum <= 0 {
			return fmt.Errorf("npc vnum %d must be positive", npc.Vnum)
		}
		switch npc.Type {
		case "shop":
			for _, si := range npc.ShopItems {
				if _, ok := s.Items[si.Vnum]; !ok {
					return fmt.Errorf("npc %d (%s) shop references unknown item vnum %d", npc.Vnum, npc.Name, si.Vnum)
				}
				if si.Price < 0 {
					return fmt.Errorf("npc %d (%s) shop item %d: price must be non-negative", npc.Vnum, npc.Name, si.Vnum)
				}
			}
		case "blacksmith", "storage", "quest", "stable_boy":
			// valid
		case "skill_teacher":
			if npc.TeachingClass <= 0 || npc.TeachingSubJob <= 0 {
				return fmt.Errorf("npc %d (%s) skill_teacher must specify positive teaching_class and teaching_sub_job", npc.Vnum, npc.Name)
			}
		case "teleporter":
			if len(npc.Destinations) == 0 {
				return fmt.Errorf("npc %d (%s) teleporter must have at least one destination", npc.Vnum, npc.Name)
			}
			for _, d := range npc.Destinations {
				if d.TargetMap <= 0 {
					return fmt.Errorf("npc %d (%s) destination %q: target_map must be positive", npc.Vnum, npc.Name, d.Name)
				}
				if d.Price < 0 {
					return fmt.Errorf("npc %d (%s) destination %q: price must be non-negative", npc.Vnum, npc.Name, d.Name)
				}
			}
		default:
			return fmt.Errorf("npc %d (%s): unknown type %q", npc.Vnum, npc.Name, npc.Type)
		}
	}
	for _, t := range s.DropTables {
		for _, e := range t.Entries {
			if _, ok := s.Items[e.Vnum]; !ok {
				return fmt.Errorf("drop table %q references unknown item vnum %d", t.ID, e.Vnum)
			}
			if e.Chance < 0 || e.Chance > 100 {
				return fmt.Errorf("drop table %q: chance %d is not a percentage", t.ID, e.Chance)
			}
			if e.Min < 1 || e.Max < e.Min {
				return fmt.Errorf("drop table %q: bad count range %d..%d", t.ID, e.Min, e.Max)
			}
		}
	}
	for _, m := range s.Mobs {
		if m.Level <= 0 {
			return fmt.Errorf("mob %d (%s): level must be positive", m.Vnum, m.Name)
		}
		if !KnownMobTypes[m.Type] {
			return fmt.Errorf("mob %d (%s): unknown or missing type %q", m.Vnum, m.Name, m.Type)
		}
		if !KnownWeaponTypes[m.WeaponType] {
			return fmt.Errorf("mob %d (%s): unknown weapon_type %q", m.Vnum, m.Name, m.WeaponType)
		}
		if m.MaxHP <= 0 {
			return fmt.Errorf("mob %d (%s): max_hp must be positive", m.Vnum, m.Name)
		}
		if m.Exp < 0 {
			return fmt.Errorf("mob %d (%s): exp must not be negative", m.Vnum, m.Name)
		}
		if m.YangMin < 0 || m.YangMax < m.YangMin {
			return fmt.Errorf("mob %d (%s): invalid yang range %d..%d", m.Vnum, m.Name, m.YangMin, m.YangMax)
		}
		switch m.Rank {
		case RankNormal:
			// Passive by default. aggro_range is simply unused here.
		case RankCursed, RankBoss:
			// A mob declared aggressive that cannot see, reach or chase a
			// player would sit there being nominally dangerous forever.
			if m.AggroRange <= 0 || m.MoveSpeed <= 0 || m.ChaseRange <= 0 {
				return fmt.Errorf("mob %d (%s) is rank %q but cannot hunt: "+
					"aggro_range %v, move_speed %v and chase_range %v must all be positive",
					m.Vnum, m.Name, m.Rank, m.AggroRange, m.MoveSpeed, m.ChaseRange)
			}
			if m.AggroRange > MaxAggroRange {
				return fmt.Errorf("mob %d (%s): aggro_range %v exceeds the %v a mob is "+
					"guaranteed to see, so it would aggro only from some positions",
					m.Vnum, m.Name, m.AggroRange, MaxAggroRange)
			}
		case RankMetin:
			// A stone does not move, hunt or leash. Silently ignoring these
			// would leave content authors believing a stone chases.
			if m.MoveSpeed != 0 || m.AggroRange != 0 || m.ChaseRange != 0 {
				return fmt.Errorf("mob %d (%s) is rank %q and cannot move, hunt or leash: "+
					"move_speed %v, aggro_range %v and chase_range %v must all be zero",
					m.Vnum, m.Name, m.Rank, m.MoveSpeed, m.AggroRange, m.ChaseRange)
			}
			if err := s.validateWaves(m); err != nil {
				return err
			}
		default:
			return fmt.Errorf("mob %d (%s): unknown rank %q", m.Vnum, m.Name, m.Rank)
		}
		// Only a stone summons. A schedule on anything else is a content author
		// expecting behaviour that will never happen.
		if m.Rank != RankMetin && len(m.Waves) > 0 {
			return fmt.Errorf("mob %d (%s) is rank %q but carries %d waves: "+
				"only rank %q summons", m.Vnum, m.Name, m.Rank, len(m.Waves), RankMetin)
		}
		if m.DropTable == "" {
			continue
		}
		if _, ok := s.DropTables[m.DropTable]; !ok {
			return fmt.Errorf("mob %d (%s) references unknown drop table %q", m.Vnum, m.Name, m.DropTable)
		}
	}
	for i, sp := range s.Spawns {
		isMob := s.Mobs[sp.MobVnum] != nil
		isNPC := s.NPCs[sp.MobVnum] != nil
		if !isMob && !isNPC {
			return fmt.Errorf("spawns.yaml entry %d references unknown mob or npc vnum %d", i, sp.MobVnum)
		}
		if isNPC && sp.Count != 1 {
			return fmt.Errorf("spawns.yaml entry %d: npc count must be 1", i)
		}
		if sp.Count <= 0 {
			return fmt.Errorf("spawns.yaml entry %d: count must be positive", i)
		}
		if sp.Region.MaxX < sp.Region.MinX || sp.Region.MaxY < sp.Region.MinY {
			return fmt.Errorf("spawns.yaml entry %d: inverted region", i)
		}
	}
	if err := s.validateWarps(); err != nil {
		return err
	}
	if err := s.validateLevels(); err != nil {
		return err
	}
	if err := s.validateSkills(); err != nil {
		return err
	}
	if err := s.validateDungeons(); err != nil {
		return err
	}
	if err := s.validateQuests(); err != nil {
		return err
	}
	return s.validateClasses()
}

func (s *Set) validateQuests() error {
	for _, q := range s.Quests {
		if q.ID <= 0 {
			return fmt.Errorf("quest id %d must be positive", q.ID)
		}
		if q.Name == "" {
			return fmt.Errorf("quest %d must have a name", q.ID)
		}
		if q.Title == "" {
			q.Title = q.Name
		}
		if q.DialogComplete == "" {
			q.DialogComplete = q.DialogEnd
		}
		if q.MinLevel <= 0 {
			return fmt.Errorf("quest %d (%s): min_level must be positive", q.ID, q.Name)
		}
		if q.StartNPC > 0 {
			if _, ok := s.NPCs[q.StartNPC]; !ok {
				return fmt.Errorf("quest %d (%s): unknown start_npc %d", q.ID, q.Name, q.StartNPC)
			}
		}
		if q.EndNPC > 0 {
			if _, ok := s.NPCs[q.EndNPC]; !ok {
				return fmt.Errorf("quest %d (%s): unknown end_npc %d", q.ID, q.Name, q.EndNPC)
			}
		}
		if q.Type == "kill" {
			if _, ok := s.Mobs[q.TargetVnum]; !ok {
				return fmt.Errorf("quest %d (%s): kill quest unknown mob vnum %d", q.ID, q.Name, q.TargetVnum)
			}
			if q.TargetCount <= 0 {
				return fmt.Errorf("quest %d (%s): kill quest target_count must be positive", q.ID, q.Name)
			}
		} else if q.Type == "collect" || q.Type == "deliver" {
			if _, ok := s.Items[q.TargetVnum]; !ok {
				return fmt.Errorf("quest %d (%s): collect quest unknown item vnum %d", q.ID, q.Name, q.TargetVnum)
			}
			if q.TargetCount <= 0 {
				return fmt.Errorf("quest %d (%s): collect quest target_count must be positive", q.ID, q.Name)
			}
		}
		if q.RewardItemVnum > 0 {
			if _, ok := s.Items[q.RewardItemVnum]; !ok {
				return fmt.Errorf("quest %d (%s): reward references unknown item vnum %d", q.ID, q.Name, q.RewardItemVnum)
			}
			if q.RewardItemCount <= 0 {
				q.RewardItemCount = 1
			}
		}
	}
	return nil
}

func (s *Set) validateDungeons() error {
	for _, d := range s.Dungeons {
		if d.Vnum <= 0 {
			return fmt.Errorf("dungeon vnum %d must be positive", d.Vnum)
		}
		if d.TemplateMap <= 0 {
			return fmt.Errorf("dungeon %d (%s): template_map must be positive", d.Vnum, d.Name)
		}
		if d.FallbackMap <= 0 {
			return fmt.Errorf("dungeon %d (%s): fallback_map must be positive", d.Vnum, d.Name)
		}
		if d.DurationSec <= 0 {
			return fmt.Errorf("dungeon %d (%s): duration_sec must be positive", d.Vnum, d.Name)
		}
	}
	return nil
}

func (s *Set) validateSkills() error {
	for _, sk := range s.Skills {
		if sk.Vnum <= 0 {
			return fmt.Errorf("skill vnum %d must be positive", sk.Vnum)
		}
		if sk.TreeID != 0 {
			if sk.ClassID < 0 || sk.ClassID >= ClassCount {
				return fmt.Errorf("skill %d (%s): invalid class_id %d", sk.Vnum, sk.Name, sk.ClassID)
			}
			if sk.TreeID < 1 || sk.TreeID > 2 {
				return fmt.Errorf("skill %d (%s): tree_id %d must be 1 or 2", sk.Vnum, sk.Name, sk.TreeID)
			}
		}
		if !KnownSkillTypes[sk.Type] {
			return fmt.Errorf("skill %d (%s): unknown type %q", sk.Vnum, sk.Name, sk.Type)
		}
		if !KnownStatScaling[sk.StatScaling] {
			return fmt.Errorf("skill %d (%s): unknown stat_scaling %q", sk.Vnum, sk.Name, sk.StatScaling)
		}
		if sk.Radius > MaxSkillRadius {
			return fmt.Errorf("skill %d (%s): radius %v exceeds maximum AoE radius %v", sk.Vnum, sk.Name, sk.Radius, MaxSkillRadius)
		}
		if sk.Radius < 0 {
			return fmt.Errorf("skill %d (%s): radius %v cannot be negative", sk.Vnum, sk.Name, sk.Radius)
		}
		if sk.Range < 0 {
			return fmt.Errorf("skill %d (%s): range %v cannot be negative", sk.Vnum, sk.Name, sk.Range)
		}
		if sk.CooldownMs < 0 {
			return fmt.Errorf("skill %d (%s): cooldown %d cannot be negative", sk.Vnum, sk.Name, sk.CooldownMs)
		}
		if sk.BaseSP < 0 {
			return fmt.Errorf("skill %d (%s): base_sp %d cannot be negative", sk.Vnum, sk.Name, sk.BaseSP)
		}
	}
	return nil
}

// validateWaves checks one stone's summon schedule. The thresholds must descend
// because the crossing loop in world walks the slice once, advancing an index,
// which is what lets a single large hit cross several rungs at a time.
//
// The rule that matters most is the last one: a summon whose proto cannot chase
// is left standing by tickMobBrain's passive early-out, and a wave of statues
// reads as an AI bug rather than as bad content.
func (s *Set) validateWaves(m *Mob) error {
	if len(m.Waves) == 0 {
		return fmt.Errorf("mob %d (%s) is rank %q but has no waves: a stone that "+
			"summons nothing is a rock", m.Vnum, m.Name, m.Rank)
	}
	prev := 100
	for i, w := range m.Waves {
		// 100 would fire on the first scratch and 0 could never be reached, so
		// neither is a threshold anyone meant to write.
		if w.AtHPPct < 1 || w.AtHPPct > 99 {
			return fmt.Errorf("mob %d (%s) wave %d: at_hp_pct %d must be between 1 and 99",
				m.Vnum, m.Name, i, w.AtHPPct)
		}
		if w.AtHPPct >= prev {
			return fmt.Errorf("mob %d (%s) wave %d: at_hp_pct %d does not fall below "+
				"the previous %d -- waves must descend", m.Vnum, m.Name, i, w.AtHPPct, prev)
		}
		prev = w.AtHPPct

		if w.Count < 1 || w.Count > MaxWaveCount {
			return fmt.Errorf("mob %d (%s) wave %d: count %d must be between 1 and %d",
				m.Vnum, m.Name, i, w.Count, MaxWaveCount)
		}
		summon, ok := s.Mobs[w.MobVnum]
		if !ok {
			return fmt.Errorf("mob %d (%s) wave %d references unknown mob vnum %d",
				m.Vnum, m.Name, i, w.MobVnum)
		}
		if summon.Rank == RankMetin {
			return fmt.Errorf("mob %d (%s) wave %d summons metin %d (%s): a stone "+
				"cannot summon another stone", m.Vnum, m.Name, i, summon.Vnum, summon.Name)
		}
		if summon.MoveSpeed <= 0 || summon.ChaseRange <= 0 {
			return fmt.Errorf("mob %d (%s) wave %d summons %d (%s), which cannot chase: "+
				"move_speed %v and chase_range %v must both be positive or the wave "+
				"stands where it spawned", m.Vnum, m.Name, i,
				summon.Vnum, summon.Name, summon.MoveSpeed, summon.ChaseRange)
		}
	}
	return nil
}

// validateLevels pins the shape awardExp relies on: rows contiguous from 1, so
// a level indexes the table directly, and a reachable requirement on every row
// below the cap, so a character can never be stuck needing zero exp forever.
func (s *Set) validateLevels() error {
	if len(s.Levels) < 2 {
		return fmt.Errorf("levels.yaml: need at least two rows (level 1 and the cap), got %d", len(s.Levels))
	}
	for i, l := range s.Levels {
		if l.Level != i+1 {
			return fmt.Errorf("levels.yaml row %d has level %d, want %d (rows must be contiguous from 1)", i, l.Level, i+1)
		}
		if i < len(s.Levels)-1 && l.Exp <= 0 {
			return fmt.Errorf("levels.yaml: level %d is below the cap and needs exp > 0", l.Level)
		}
	}
	return nil
}

// validateClasses requires exactly ClassCount classes with ids 0..ClassCount-1,
// because the class index is derived from the appearance a client chose at
// creation and a missing row would fail at the moment that character enters.
func (s *Set) validateClasses() error {
	if s.MaxStatValue < 1 {
		return fmt.Errorf("classes.yaml: max_stat must be at least 1, got %d", s.MaxStatValue)
	}
	if s.StatusPointsPerLevel < 0 {
		return fmt.Errorf("classes.yaml: status_points_per_level must not be negative, got %d", s.StatusPointsPerLevel)
	}
	if len(s.Classes) != ClassCount {
		return fmt.Errorf("classes.yaml: expected exactly %d classes, got %d", ClassCount, len(s.Classes))
	}
	seen := make([]bool, ClassCount)
	for _, c := range s.Classes {
		if c == nil {
			return fmt.Errorf("classes.yaml: nil class entry")
		}
		if c.ID < 0 || c.ID >= ClassCount {
			return fmt.Errorf("classes.yaml: class id %d is outside 0..%d", c.ID, ClassCount-1)
		}
		if seen[c.ID] {
			return fmt.Errorf("classes.yaml: class id %d declared twice", c.ID)
		}
		seen[c.ID] = true
		if c.Name == "" {
			return fmt.Errorf("classes.yaml: class %d has no name", c.ID)
		}
		if len(c.Trees) != 2 {
			return fmt.Errorf("classes.yaml: class %d (%s) must define exactly 2 skill trees, got %d", c.ID, c.Name, len(c.Trees))
		}
		for i, tr := range c.Trees {
			if tr.ID != i+1 || tr.Name == "" {
				return fmt.Errorf("classes.yaml: class %d (%s) tree %d has invalid id or empty name", c.ID, c.Name, i+1)
			}
		}
		for _, st := range []struct {
			name string
			v    int
		}{{"st", c.ST}, {"ht", c.HT}, {"dx", c.DX}, {"iq", c.IQ}} {
			if st.v < 1 {
				return fmt.Errorf("classes.yaml: %s: starting %s must be at least 1, got %d", c.Name, st.name, st.v)
			}
			if st.v > s.MaxStatValue {
				return fmt.Errorf("classes.yaml: %s: starting %s %d exceeds max_stat %d", c.Name, st.name, st.v, s.MaxStatValue)
			}
		}
		if c.BaseHP <= 0 {
			return fmt.Errorf("classes.yaml: %s: base_hp must be positive, got %d", c.Name, c.BaseHP)
		}
		for _, co := range []struct {
			name string
			v    int
		}{{"base_sp", c.BaseSP}, {"hp_per_ht", c.HPPerHT}, {"sp_per_iq", c.SPPerIQ},
			{"hp_per_level", c.HPPerLevel}, {"sp_per_level", c.SPPerLevel}} {
			if co.v < 0 {
				return fmt.Errorf("classes.yaml: %s: %s must not be negative, got %d", c.Name, co.name, co.v)
			}
		}
		for _, w := range []struct {
			name string
			w    StatWeights
		}{{"attack", c.Attack}, {"defense", c.Defense}} {
			if w.w.Div <= 0 {
				return fmt.Errorf("classes.yaml: %s: %s.div must be positive, got %d", c.Name, w.name, w.w.Div)
			}
			if w.w.ST < 0 || w.w.HT < 0 || w.w.DX < 0 || w.w.IQ < 0 {
				return fmt.Errorf("classes.yaml: %s: %s weights must not be negative", c.Name, w.name)
			}
		}
	}
	return nil
}

// validateWarps checks a warp at load rather than at the moment somebody walks
// onto it. A pad that leads nowhere is content that looks fine in the file and
// strands a player at runtime, which is exactly the class of failure this
// package exists to make impossible.
//
// It cannot check that the destination is walkable -- collision lives in
// world.CollisionMap and gamedata deliberately knows nothing about it -- so
// Registry does that at boot, where both halves are in scope.
func (s *Set) validateWarps() error {
	seen := map[string]bool{}
	maps := map[int]bool{}
	for _, sp := range s.Spawns {
		maps[sp.MapID] = true
	}
	for i, w := range s.Warps {
		if w.ID == "" {
			return fmt.Errorf("warps.yaml entry %d: id must not be empty", i)
		}
		if seen[w.ID] {
			return fmt.Errorf("warps.yaml: duplicate warp id %q", w.ID)
		}
		seen[w.ID] = true
		if w.MapID == w.TargetMap {
			return fmt.Errorf("warps.yaml: %s leads to its own map; a warp joins two maps", w.ID)
		}
		if w.Radius <= 0 {
			return fmt.Errorf("warps.yaml: %s has radius %g; it could never be stepped on", w.ID, w.Radius)
		}
		// A pad wider than the area a player is guaranteed to see would trigger
		// from outside the region the client was told about. Same ceiling as
		// aggro range, and for the same reason.
		if w.Radius > MaxAggroRange {
			return fmt.Errorf("warps.yaml: %s has radius %g, above the guaranteed vision radius %g",
				w.ID, w.Radius, MaxAggroRange)
		}
		if w.MinLevel < 0 {
			return fmt.Errorf("warps.yaml: %s has a negative min_level", w.ID)
		}
		// A destination map with no spawns is almost always a typo'd id. It is
		// not fatal in principle -- an empty map is legal -- but it has never
		// yet been what anyone meant.
		if !maps[w.TargetMap] {
			return fmt.Errorf("warps.yaml: %s targets map %d, which has no spawns; check the id",
				w.ID, w.TargetMap)
		}
	}
	return nil
}

// RolledDrop is one concrete stack produced by a drop roll.
type RolledDrop struct {
	Vnum  int
	Count int
}

// RollDrops evaluates a drop table. Each entry is an independent roll, so one
// kill may yield several stacks.
func (s *Set) RollDrops(tableID string, rng *rand.Rand) []RolledDrop {
	t, ok := s.DropTables[tableID]
	if !ok {
		return nil
	}
	var out []RolledDrop
	for _, e := range t.Entries {
		if rng.IntN(100) >= e.Chance {
			continue
		}
		count := e.Min
		if e.Max > e.Min {
			count += rng.IntN(e.Max - e.Min + 1)
		}
		out = append(out, RolledDrop{Vnum: e.Vnum, Count: count})
	}
	return out
}

func readYAML(path string, out any) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read %s: %w", filepath.Base(path), err)
	}
	if err := yaml.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("parse %s: %w", filepath.Base(path), err)
	}
	return nil
}
