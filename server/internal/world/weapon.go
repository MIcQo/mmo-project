package world

import (
	"hash/fnv"

	"mmo/server/internal/db"
)

// WeaponType selects which attack animation the client plays -- for the wielder
// and for every observer, since it travels in Spawn and EntityWeapon.
//
// These values are wire format. The names come from `weapon_type` in
// items.yaml and mobs.yaml; an unrecognised name falls back to unarmed rather
// than failing, so adding a weapon to content cannot break a running server.
type WeaponType uint8

const (
	WeaponUnarmed  WeaponType = 0
	WeaponSword1H  WeaponType = 1
	WeaponDagger   WeaponType = 2
	WeaponAxe2H    WeaponType = 3
	WeaponStaff    WeaponType = 4
	WeaponCrossbow WeaponType = 5
)

var weaponTypeByName = map[string]WeaponType{
	"":         WeaponUnarmed,
	"unarmed":  WeaponUnarmed,
	"sword_1h": WeaponSword1H,
	"dagger":   WeaponDagger,
	"axe_2h":   WeaponAxe2H,
	"staff":    WeaponStaff,
	"crossbow": WeaponCrossbow,
}

func ParseWeaponType(name string) WeaponType {
	if wt, ok := weaponTypeByName[name]; ok {
		return wt
	}
	return WeaponUnarmed
}

// PlayerAppearanceCount is how many player models the client ships: the eight
// Metin2 class-gender bodies, indexed 0..7 by CreateCharacter.appearance.
const PlayerAppearanceCount = 8

// PlayerAppearance is the fallback model picker for a character with no stored
// appearance (a row that predates the column). It hashes the *name* rather than
// the row id so the look is stable across a database reset, and so characters
// created back to back do not march through the models in order.
func PlayerAppearance(name string) uint32 {
	h := fnv.New32a()
	_, _ = h.Write([]byte(name))
	return h.Sum32() % PlayerAppearanceCount
}

const (
	EquipSlotWeapon   = 0
	EquipSlotHelmet   = 1
	EquipSlotArmour   = 2
	EquipSlotShield   = 3
	EquipSlotNecklace = 4
	EquipSlotEarring  = 5
	EquipSlotBracelet = 6
	EquipSlotShoes    = 7
	EquipSlotTalisman = 8
	EquipSlotGloves   = 9
)

func EquipSlotNameToIndex(name string) int {
	switch name {
	case "weapon":
		return EquipSlotWeapon
	case "helmet":
		return EquipSlotHelmet
	case "armor", "armour":
		return EquipSlotArmour
	case "shield":
		return EquipSlotShield
	case "necklace":
		return EquipSlotNecklace
	case "earring":
		return EquipSlotEarring
	case "bracelet":
		return EquipSlotBracelet
	case "shoes":
		return EquipSlotShoes
	case "talisman":
		return EquipSlotTalisman
	case "gloves":
		return EquipSlotGloves
	default:
		return -1
	}
}

// InventoryEntry is the item representation held in memory by the zone actor.
type InventoryEntry struct {
	InstanceID  int64
	Vnum        int
	Count       int
	Window      int
	Slot        int
	RefineLevel int
	Sockets     [3]int
	Attrs       [5]db.ItemAttr
	Width       int
	Height      int
}
