# The UI's geometry, in one table.
#
# Every size here was measured off the reference screenshot on the official
# wiki (`User_Interface.png`, 1680x1050, at 1:1 UI scale). The 32-pixel item
# slot is the anchor the rest follows: a 5-wide inventory grid is 160 plus
# chrome, which is the 176-wide window the reference shows.
#
# This is the spec *and* the test fixture, which is the point. The headless
# smoke test walks it and asserts every entry, so a layout change that does not
# update this table fails, and a table entry with no node behind it fails too.
# Neither can drift quietly.
#
# **The expected counts below are literals, deliberately.** Writing them as
# `INVENTORY_COLUMNS * INVENTORY_ROWS` would make the spec derive from the same
# constants the windows build themselves from, and the two would then always
# agree -- a test that cannot fail. Verified by changing INVENTORY_ROWS and
# watching the suite go red.
#
# Positions are defaults for the 1280x720 base viewport. Windows are draggable,
# so a position is where a window *opens*, not where it stays; the engine's
# canvas_items stretch scales all of it to the real window.
class_name LayoutSpec
extends RefCounted

const SLOT := 32.0
const INVENTORY_COLUMNS := 5
const INVENTORY_ROWS := 9
const INVENTORY_PAGES := 4
const QUICKSLOTS := 8
const EXP_PEARLS := 4

# Chat channels, generated from schema/packets.yaml via Packets.gd.
const CHAT_CHANNELS := Packets.CHAT_TYPE_CHANNELS

const INVENTORY_TABS := ["I", "II", "III", "IV"]
const EQUIPMENT_TABS := ["I", "II"]

# The equipment paper-doll, in the reference's arrangement: a 3x5 grid with the
# character silhouette in the middle column. "" is the silhouette, "-" is a gap.
const EQUIPMENT_SLOTS := [
	"Helmet",   "",  "Necklace",
	"Weapon",   "",  "Shield",
	"Armour",   "",  "Earring",
	"Bracelet", "",  "Shoes",
	"Talisman", "",  "Gloves",
]

# name -> geometry. `path` is relative to the HUD's CanvasLayer for anything in
# the always-on HUD, and is the window's own root for a window.
# A static var rather than a const: Vector2() is not a constant expression in
# GDScript, and the sizes are the point of the table.
static var ELEMENTS := {
	# --- always on screen ---------------------------------------------------
	"vitals": {
		"path": "Root/Vitals", "wiki": "25/26/27",
		"size": Vector2(112, 39), "bars": 3, "bar_size": Vector2(100, 7),  # 25/26/27
	},
	"exp_pearls": {
		"path": "Root/ExpPearls", "wiki": "15",
		"size": Vector2(116, 26), "pearls": 4,
	},
	"quickslots": {
		"path": "Root/Quickslots", "wiki": "28",
		"size": Vector2(296, 36), "slots": 8, "pages": 4,
	},
	"radar": {
		"path": "Root/Radar", "wiki": "10",
		"size": Vector2(128, 128),
	},
	"window_buttons": {
		"path": "Root/WindowButtons", "wiki": "16/29/38",
		"size": Vector2(104, 24), "buttons": 3,
	},
	"fps": {
		"path": "Root/Fps", "wiki": "-",
		"size": Vector2(80, 16),
	},
	"target_frame": {
		"path": "Root/TargetFrame", "wiki": "-",
		"size": Vector2(220, 34),
	},

	# --- windows ------------------------------------------------------------
	"character": {
		"window": true, "title": "Character", "wiki": "16",
		"size": Vector2(204, 286), "at": Vector2(14, 90),
		"tabs": ["Status", "Abilities", "Emotions", "Missions"],
		"tabs_node": "Body/Box/Tabs",
	},
	"inventory": {
		"window": true, "title": "Inventory", "wiki": "29",
		"size": Vector2(176, 384), "at": Vector2(1092, 168),
		"tabs": ["I", "II", "III", "IV"], "tabs_node": "Body/Box/Pages", "slots": 45,   # 5 wide, 9 deep
	},
	# The reference stacks the equipment window directly above the inventory. At
	# the 1280x720 the layout is authored against there is no room for both plus
	# the radar, which is always on screen and owns the top-right, so equipment
	# opens to the inventory's left instead. Both are draggable anyway.
	"equipment": {
		"window": true, "title": "Equipment Window", "wiki": "30",
		"size": Vector2(176, 218), "at": Vector2(908, 168),
		"tabs": ["I", "II"], "tabs_node": "Body/Box/Pages", "slots": 10,   # 15 doll cells, 5 of which are the silhouette
	},
	"chat": {
		"window": true, "title": "Chat-log", "wiki": "4",
		"size": Vector2(430, 180), "at": Vector2(14, 470),
		"tabs": Packets.CHAT_TYPE_CHANNELS,
		"tabs_node": "Body/Box/Channels",
	},
	"big_map": {
		"window": true, "title": "World Map", "wiki": "7",
		"size": Vector2(380, 420), "at": Vector2(440, 130),
	},
	"respawn": {"path": "Root/RespawnDialog", "size": Vector2(320, 160)},
	"shop": {"window": true, "title": "Shop", "size": Vector2(200, 260), "at": Vector2(400, 200)},
	"refine": {"window": true, "title": "Blacksmith Refinement", "size": Vector2(220, 180), "at": Vector2(400, 200)},
	"teleport": {"window": true, "title": "Teleporter", "size": Vector2(220, 260), "at": Vector2(400, 200)},
	"trade": {"window": true, "title": "Trade", "wiki": "3", "size": Vector2(360, 260), "at": Vector2(400, 200)},
	"party_frame": {"path": "Root/PartyFrame", "wiki": "2", "size": Vector2(160, 200)},
	"quest_dialog": {"window": true, "title": "Quest", "size": Vector2(320, 240), "at": Vector2(400, 200)},
	"quest": {"window": true, "title": "Quest Log", "wiki": "22", "size": Vector2(280, 320), "at": Vector2(400, 200)},
	# One inventory page: 5 wide, 9 deep. `panel_slots` says to count the Panels
	# under Body rather than nodes named "Slot", because ItemGrid builds its
	# cells in code and does not name them.
	"safebox": {
		"window": true, "title": "Safebox", "wiki": "32",
		"size": Vector2(176, 350), "at": Vector2(400, 200),
		"slots": 45, "panel_slots": true,
	},
	"guild": {"window": true, "title": "Guild", "wiki": "5", "size": Vector2(240, 280), "at": Vector2(400, 200)},
	"community": {"window": true, "title": "Community", "wiki": "37", "size": Vector2(200, 260), "at": Vector2(400, 200)},
	"system_menu": {"window": true, "title": "System", "size": Vector2(140, 180), "at": Vector2(570, 270)},
}


# windows lists the entries that are draggable windows rather than fixed HUD
# furniture.
static func windows() -> Array:
	var out := []
	for name in ELEMENTS:
		if ELEMENTS[name].get("window", false):
			out.append(name)
	return out
