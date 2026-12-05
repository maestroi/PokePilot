package skill

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/maestroi/pokepilot/emu"
	gameruntime "github.com/maestroi/pokepilot/game"
	"github.com/maestroi/pokepilot/red/state"
	"github.com/maestroi/pokepilot/red/sym"
	"github.com/maestroi/pokepilot/world"
)

const (
	capCanCut                     gameruntime.CapabilityID = "can_cut"
	capCanSurf                    gameruntime.CapabilityID = "can_surf"
	capCanMoveBoulders            gameruntime.CapabilityID = "can_move_boulders"
	capCanClearSnorlax            gameruntime.CapabilityID = "can_clear_snorlax"
	capCanExitMtMoon              gameruntime.CapabilityID = "can_exit_mt_moon"
	capCanPassCeruleanRobbedHouse gameruntime.CapabilityID = "can_pass_cerulean_robbed_house"
	capCanBoardSSAnne             gameruntime.CapabilityID = "can_board_ss_anne"
	capCanLeaveViridianNorth      gameruntime.CapabilityID = "can_leave_viridian_north"
	capCanLeavePewterEast         gameruntime.CapabilityID = "can_leave_pewter_east"
	capCanPassRoute22Gate         gameruntime.CapabilityID = "can_pass_route22_gate"
	capCanEnterCeruleanCave       gameruntime.CapabilityID = "can_enter_cerulean_cave"
	capCanEnterSaffron            gameruntime.CapabilityID = "can_enter_saffron"
	capCanEnterViridianGym        gameruntime.CapabilityID = "can_enter_viridian_gym"
)

const (
	semanticPalletTownMap    uint8 = 0x00
	semanticViridianCityMap  uint8 = 0x01
	semanticPewterCityMap    uint8 = 0x02
	semanticCeruleanCityMap  uint8 = 0x03
	semanticLavenderTownMap  uint8 = 0x04
	semanticVermilionCityMap uint8 = 0x05
	semanticCinnabarMap      uint8 = 0x08
	semanticSaffronCityMap   uint8 = 0x0A
	semanticRoute2Map        uint8 = 0x0D
	semanticRoute3Map        uint8 = 0x0E
	semanticRoute5Map        uint8 = 0x10
	semanticRoute6Map        uint8 = 0x11
	semanticRoute7Map        uint8 = 0x12
	semanticRoute8Map        uint8 = 0x13
	semanticRoute9Map        uint8 = 0x14
	semanticRoute11Map       uint8 = 0x16
	semanticRoute21Map       uint8 = 0x20

	// The four guardhouses ringing Saffron (map type GATE) each block
	// passage until BIT_GAVE_SAFFRON_GUARDS_DRINK is set; giving any one
	// guard a drink sets the flag and opens all four permanently
	// (pokered/scripts/Route5Gate.asm and its Route6/7/8 siblings). Each
	// guardhouse's own warps all resolve back to its route (its object data
	// has no warp into Saffron; Saffron's own warp list has no warp into any
	// guardhouse either), so the guardhouse is a self-contained room that
	// bridges two ends of the SAME route map, and the guard blocks crossing
	// it on foot-collision coordinates the static block map does not
	// encode. The real border crossing into Saffron is the plain map
	// connection declared on both headers.
	//
	// Only the Saffron-facing half of each guardhouse is a route gate. The
	// outside-facing half must stay routable while the drink flag is absent:
	// OpenSaffronGate deliberately enters Route 7's west half, walks to the
	// trigger at x=3, and gives the guard the drink from there. Treating every
	// route<->guardhouse warp as gated makes the prerequisite impossible to
	// satisfy because the skill cannot even enter the room that owns it.
	route5GateMap uint8 = 0x46
	route6GateMap uint8 = 0x49
	route8GateMap uint8 = 0x4F

	route5SaffronWarpY     uint8 = 33
	route5GateSaffronWarpY uint8 = 5
	route6SaffronWarpY     uint8 = 1
	route6GateSaffronWarpY uint8 = 0
	route7SaffronWarpX     uint8 = 18
	route7GateSaffronWarpX uint8 = 5
	route8SaffronWarpX     uint8 = 1
	route8GateSaffronWarpX uint8 = 0

	ceruleanTrashedHouseMap        uint8 = 0x3e
	ceruleanTrashedHouseFrontWarpX uint8 = 27
	ceruleanTrashedHouseFrontWarpY uint8 = 11

	// Vermilion's harbor guard checks the S.S. Ticket immediately before
	// these two city -> dock warps. The reverse dock -> city edge remains
	// open, including after HM01 starts the departure sequence.
	semanticVermilionDockMap uint8 = 0x5E
	vermilionDockWarpY       uint8 = 31
	vermilionDockWarpX1      uint8 = 18
	vermilionDockWarpX2      uint8 = 19

	// Route 22 Gate's north exits onto Route 23. The Boulder Badge guard
	// fires on the approach tiles at y=2 (pokered/scripts/Route22Gate.asm)
	// and pushes the player south when the badge is absent; the reverse
	// Route 23 -> gate edge stays ordinary so a party already on Route 23
	// can always leave.
	route22GateNorthWarpY  uint8 = 0
	route22GateNorthWarpX1 uint8 = 4
	route22GateNorthWarpX2 uint8 = 5

	// The ladder out of Mt. Moon B2F's fossil corridor
	// (pokered/data/maps/objects/MtMoonB2F.asm: warp_event 5, 7).
	mtMoonB2FMap       uint8 = 0x3D
	mtMoonB2FExitWarpX uint8 = 5
	mtMoonB2FExitWarpY uint8 = 7
)

// redRouteCapabilities is the Red adapter projection from RAM/party mechanics
// into the portable route vocabulary. A field move counts only when Travel can
// use it now, including the existing safe auto-teach path. Story/item encoding
// stays entirely on this side of the boundary.
func redRouteCapabilities(romData []byte, mem *state.Mem) gameruntime.CapabilitySet {
	caps := gameruntime.NewCapabilitySet()
	field := []struct {
		move FieldMove
		id   gameruntime.CapabilityID
	}{
		{FieldCut, capCanCut},
		{FieldSurf, capCanSurf},
		{FieldStrength, capCanMoveBoulders},
	}
	for _, entry := range field {
		capability := FieldCapabilityFor(mem, entry.move)
		if capability.Usable || CanPrepareFieldMove(romData, mem, entry.move) {
			caps[entry.id] = true
		}
	}

	inv := state.DecodeInventory(mem)
	facts := state.DecodeStoryFacts(mem, inv)
	if facts.PokedexAcquired {
		caps[capCanLeaveViridianNorth] = true
	}
	if state.DecodeProgress(mem).Has(state.BadgeBoulder) {
		caps[capCanLeavePewterEast] = true
		// Same durable badge opens Route 22 Gate's north exit onto Route 23
		// (pokered/scripts/Route22Gate.asm). Keep a dedicated capability so
		// reachability names the missing gate rather than Pewter's east road.
		caps[capCanPassRoute22Gate] = true
	}
	if state.MainStoryComplete(mem) {
		// The Hall of Fame script hides the Cerulean Cave guard
		// (pokered/scripts/HallOfFame.asm, TOGGLE_CERULEAN_CAVE_GUY).
		caps[capCanEnterCeruleanCave] = true
	}
	if facts.MtMoonFossilAcquired {
		caps[capCanExitMtMoon] = true
	}
	if facts.SSTicketAcquired {
		caps[capCanPassCeruleanRobbedHouse] = true
		// Receiving HM01 is the point of no return for the ship: the next
		// dock exit runs the departure script, after which Vermilion's guard
		// refuses harbor access. Do not let the immutable ROM graph advertise
		// stale S.S. Anne destinations once that progression is complete.
		if !facts.HM01Acquired {
			caps[capCanBoardSSAnne] = true
		}
	}
	if facts.PokeFluteAcquired {
		caps[capCanClearSnorlax] = true
	}
	if facts.SaffronGateOpen {
		caps[capCanEnterSaffron] = true
	}
	if facts.ViridianGymOpen {
		caps[capCanEnterViridianGym] = true
	}
	// GameCornerSetRocketHideoutDoorTile keeps the poster stair a wall
	// until this flag. Project it so routing can tell a closed warp table
	// entry from the stair the poster script has already opened.
	if state.HasEvent(mem, state.EventFoundRocketHideout) {
		caps[capCanEnterRocketHideout] = true
	}
	addAuditedRedRouteCapabilities(mem, caps)
	return caps
}

func semanticMapPlace(mapID uint8) gameruntime.PlaceID {
	return gameruntime.CanonicalID(strings.ReplaceAll(state.MapName(mapID), "_", " "))
}

func semanticTransition(id string, edge world.Edge, requires ...gameruntime.CapabilityID) gameruntime.Transition {
	t := gameruntime.Transition{
		ID:       id,
		From:     semanticMapPlace(edge.From),
		To:       semanticMapPlace(edge.To),
		Requires: requires,
	}
	for _, requirement := range requires {
		if requirement == capCanSurf {
			t.PortBypass = true
			break
		}
	}
	return t
}

// redRouteTransitionForEdge maps representative existing Red gates onto the
// portable transition model. The router never sees these map ids; they are
// adapter facts attached to ordinary geometric edges.
func saffronGuardhouseCrossingEdge(edge world.Edge) bool {
	if edge.Kind != world.EdgeWarp {
		return false
	}
	switch {
	case edge.From == semanticRoute5Map && edge.To == route5GateMap:
		return edge.WarpY == route5SaffronWarpY
	case edge.From == route5GateMap && edge.To == semanticRoute5Map:
		return edge.WarpY == route5GateSaffronWarpY
	case edge.From == semanticRoute6Map && edge.To == route6GateMap:
		return edge.WarpY == route6SaffronWarpY
	case edge.From == route6GateMap && edge.To == semanticRoute6Map:
		return edge.WarpY == route6GateSaffronWarpY
	case edge.From == semanticRoute7Map && edge.To == route7GateMap:
		return edge.WarpX == route7SaffronWarpX
	case edge.From == route7GateMap && edge.To == semanticRoute7Map:
		return edge.WarpX == route7GateSaffronWarpX
	case edge.From == semanticRoute8Map && edge.To == route8GateMap:
		return edge.WarpX == route8SaffronWarpX
	case edge.From == route8GateMap && edge.To == semanticRoute8Map:
		return edge.WarpX == route8GateSaffronWarpX
	default:
		return false
	}
}

func redRouteTransitionForEdge(edge world.Edge) (gameruntime.Transition, bool) {
	if transition, ok := redAuditedRouteTransitionForEdge(edge); ok {
		return transition, true
	}
	pair := func(a, b uint8) bool {
		return (edge.From == a && edge.To == b) || (edge.From == b && edge.To == a)
	}
	switch {
	case edge.From == semanticViridianCityMap && edge.To == semanticRoute2Map && edge.Kind == world.EdgeConnection:
		// Viridian's old man physically blocks the north road until Oak's
		// parcel/Pokedex story has completed. This must be an EDGE gate, not
		// only a "Route 2" destination filter: once a farther place becomes
		// known, routing to Pewter/Forest would otherwise plan straight through
		// the still-closed road.
		t := semanticTransition("red:viridian_north_pokedex", edge, capCanLeaveViridianNorth)
		t.Gate = true
		return t, true
	case edge.From == semanticPewterCityMap && edge.To == semanticRoute3Map && edge.Kind == world.EdgeConnection:
		// The Pewter east-exit NPC blocks Route 3 until Brock is beaten. Like
		// Viridian's old man, the lock belongs to the edge so every downstream
		// destination inherits it; filtering only the named Route 3 waypoint
		// is not enough once Mt. Moon/Cerulean are known.
		t := semanticTransition("red:pewter_east_boulder", edge, capCanLeavePewterEast)
		t.Gate = true
		return t, true
	case edge.From == semanticViridianCityMap && edge.To == viridianGymMap && edge.Kind == world.EdgeWarp:
		// Viridian's Gym warp is present in the immutable ROM graph even while
		// the city script intercepts its doorway and prints "The GYM's doors
		// are locked". Treat the scripted door as a passive forward gate so a
		// generic GoTo cannot repeatedly walk into that text box before the
		// durable open-gym event is set (#2140). The reverse gym->city warp
		// stays ordinary so a resumed checkpoint inside the gym can always
		// leave.
		t := semanticTransition("red:viridian_gym_open", edge, capCanEnterViridianGym)
		t.Gate = true
		return t, true
	case edge.From == mtMoonB2FMap && edge.Kind == world.EdgeWarp &&
		edge.WarpX == mtMoonB2FExitWarpX && edge.WarpY == mtMoonB2FExitWarpY:
		// A gate, not an action: nothing is performed to open the fossil
		// corridor, its Super Nerd simply stops standing in it. B2F's rooms
		// are disconnected from one another, so treating this ladder as a
		// pivot once the story flag is set would route between rooms that
		// share nothing but a floor.
		t := semanticTransition("red:mt_moon_exit", edge, capCanExitMtMoon)
		t.Gate = true
		return t, true
	case edge.From == semanticCeruleanCityMap && edge.To == ceruleanTrashedHouseMap &&
		edge.Kind == world.EdgeWarp && edge.WarpX == ceruleanTrashedHouseFrontWarpX &&
		edge.WarpY == ceruleanTrashedHouseFrontWarpY:
		// Before Bill gives the S.S. Ticket the guard occupies the approach
		// tile in front of the robbed house. Bill's script moves that guard;
		// the house's rear hole then changes walkable component and opens the
		// real road south to Route 5. This is a precondition, not an action.
		t := semanticTransition("red:cerulean_robbed_house", edge, capCanPassCeruleanRobbedHouse)
		t.Gate = true
		return t, true
	case edge.From == semanticVermilionCityMap && edge.To == semanticVermilionDockMap &&
		edge.Kind == world.EdgeWarp && edge.WarpY == vermilionDockWarpY &&
		(edge.WarpX == vermilionDockWarpX1 || edge.WarpX == vermilionDockWarpX2):
		// The sailor one row north of the harbor warps checks S.S. Ticket and
		// pushes the player back when it is absent. Represent that scripted
		// guard as a gate on the forward warp so reachability can explain why
		// the ship is inaccessible instead of repeatedly walking into text.
		t := semanticTransition("red:ss_anne_ticket", edge, capCanBoardSSAnne)
		t.Gate = true
		return t, true
	case edge.From == semanticCeruleanCityMap && edge.To == ceruleanCave1FMap && edge.Kind == world.EdgeWarp:
		// The cave guard blocks the entrance until the Hall of Fame; the
		// reverse edge stays ordinary so a save inside can always leave.
		t := semanticTransition("red:cerulean_cave_guard", edge, capCanEnterCeruleanCave)
		t.Gate = true
		return t, true
	case edge.From == route22GateMap && edge.To == route23Map &&
		edge.Kind == world.EdgeWarp && edge.WarpY == route22GateNorthWarpY &&
		(edge.WarpX == route22GateNorthWarpX1 || edge.WarpX == route22GateNorthWarpX2):
		// Route 22 Gate's north warps are present in the ROM graph before Brock
		// is beaten. The guard at y=2 prints "I can't let you pass" and pushes
		// the player south (run-21a180fnt0cmdmv37zchvhxg). Gate the forward
		// edge so "go to route 23" reports the Boulder Badge prerequisite
		// instead of looping on that text box until stagnation.
		t := semanticTransition("red:route22_gate_boulder", edge, capCanPassRoute22Gate)
		t.Gate = true
		return t, true
	case pair(semanticCeruleanCityMap, semanticRoute9Map):
		// The immutable ROM collision splits Route 9 into a Cerulean-side
		// component and a Route 10-side component, joined only by the live Cut
		// tree. Annotate only Route 9 -> Cerulean: a player already on the
		// Cerulean-side component must still leave without Cut (issue #815),
		// and Cerulean -> Route 9 must stay ordinary geometry so a TO-side
		// PivotOnly landing relax cannot invent a direct east-edge crossing
		// from Cerulean's west bank (run-os1jmuuqpc1033zjhq2at3qz4).
		if edge.From != semanticRoute9Map {
			return gameruntime.Transition{}, false
		}
		t := semanticTransition("red:route9_cut", edge, capCanCut)
		t.PivotOnly = true
		return t, true
	case pair(semanticRoute9Map, route10Map):
		// FROM-side Cut bridge: the tree is on Route 9, so with can_cut the
		// router must skip canExit toward Route 10 while keeping Route 10's
		// north/south landing authoritative. PivotOnly alone only relaxes the
		// far landing; PortBypass alone also discards it. Together they mean
		// "skip source canExit, keep destination components" so a west-side
		// checkpoint reaches Rock Tunnel instead of inventing Saffron
		// (run-os1jmuuqpc1033zjhq2at3qz4). Route 10 -> Route 9 stays ordinary.
		if edge.From != semanticRoute9Map {
			return gameruntime.Transition{}, false
		}
		t := semanticTransition("red:route9_cut", edge, capCanCut)
		t.PivotOnly = true
		t.PortBypass = true
		return t, true
	case pair(semanticSaffronCityMap, semanticRoute5Map),
		pair(semanticSaffronCityMap, semanticRoute6Map),
		pair(semanticSaffronCityMap, semanticRoute7Map),
		pair(semanticSaffronCityMap, semanticRoute8Map),
		saffronGuardhouseCrossingEdge(edge):
		// The route's plain border connection into Saffron and only the
		// Saffron-facing guardhouse warps are gated by the drink. The outside
		// guardhouse entrance stays available so the progression skill can enter
		// the room and trigger the guard script that satisfies this prerequisite.
		t := semanticTransition("red:saffron_guard_drink", edge, capCanEnterSaffron)
		t.Gate = true
		return t, true
	case pair(semanticVermilionCityMap, vermilionGymMap):
		// The same Cut tree sits on both sides of this warp in the immutable
		// ROM collision: entering blocks on it exactly as leaving does, since
		// the static graph never sees the tree as cut (that state lives only
		// in the currently-loaded map's live WRAM, not in the precomputed
		// components used for the far side of a multi-map route). Treating
		// only city->gym as the pivot left comp3 (yard around (12,19)) and
		// comp1 (the street) provably disconnected when leaving, so
		// PostSurgeCeladonProgression died with "world: no route" right after
		// Surge on every run (run-3djisxgsy3dgzpnsde2inzyuh round 7).
		return semanticTransition("red:vermilion_gym_cut", edge, capCanCut), true
	case pair(semanticPalletTownMap, semanticRoute21Map),
		pair(semanticRoute21Map, semanticCinnabarMap):
		return semanticTransition("red:route21_surf", edge, capCanSurf), true
	case edge.To == route12Map &&
		(edge.From == semanticRoute11Map || edge.From == semanticLavenderTownMap):
		// Route 12's Snorlax is a live object at (10,62), inside the map rather
		// than on either connection. The immutable graph therefore sees a fake
		// Route 11 -> Route 12 -> Lavender shortcut before the Poké Flute and
		// can strand Red beside the sleeper. Treat entering this corridor from
		// either early-game side as a precondition gate. The reverse edges stay
		// open so a legacy/pre-fix checkpoint already on Route 12 can escape.
		t := semanticTransition("red:route12_snorlax_access", edge, capCanClearSnorlax)
		t.Gate = true
		return t, true
	case pair(route12Map, route13Map):
		// Snorlax is an executable blocker, but reaching it must not create a
		// magic exit from another disconnected component. PivotOnly preserves
		// ordinary FROM-side port reachability while still letting the owned
		// transition wake/battle Snorlax and relax the landing after that world
		// change. This keeps Route 13's west trainer pocket from selecting an
		// unreachable north seam without turning the action into a passive gate.
		//
		// Leaving Route 12 southward additionally skips source canExit: the
		// asleep sprite splits Route 12 into the Route 11 landing pocket, the
		// north road and the south road, and each reaches one of the ROM's
		// flute stands but only the south road reaches Route 13's port. Without
		// the bypass the Route 11 pocket had no forward edge and GoTo walked
		// straight back out to Route 11 (run-1mey4xe5t2w04, triage
		// 1abf42a379bea7c3). The executor picks the stand in the player's pocket.
		t := semanticTransition("red:route12_snorlax", edge, capCanClearSnorlax)
		t.PivotOnly = true
		t.PortBypass = edge.From == route12Map
		return t, true
	case pair(victoryRoad1FMap, victoryRoad2FMap),
		pair(victoryRoad2FMap, victoryRoad3FMap):
		// red:victory_road_strength is a pivot: it grants skipCanExit, so the
		// router may offer the crossing even when the player's walkable
		// component cannot reach its pad. That privilege is only sound when the
		// adapter can actually perform an action that opens the pad. Descending
		// 2F -> 1F owns no boulder objective — the 1F switch gates the climb
		// into 2F, not the drop back out — so annotating it turned its (0,8) pad
		// into a phantom first hop at MAP level. MEASURED on
		// run-2fgn1nak1rmjho8sqyiogre6h and run-3dtp99mx0jn3ickoqlj1k6iue: from
		// Victory Road 2F's sealed ladder pocket at (25,14) the router offered
		// that pad, the executor had nothing to do, and every recovery route out
		// of the pocket was priced through a crossing the player could not make.
		// Ask the executor which crossings it owns instead of assuming the map
		// pair is symmetric, so the two can never drift apart again.
		if _, ok := victoryRoadSectionForTransition(edge); !ok {
			return gameruntime.Transition{}, false
		}
		return semanticTransition("red:victory_road_strength", edge, capCanMoveBoulders), true
	case edge.From == rocketHideoutB1FMap && edge.Kind == world.EdgeWarp &&
		((edge.To == gameCornerMap && edge.WarpX == rocketB1FGameCornerWarpX && edge.WarpY == rocketB1FGameCornerWarpY) ||
			(edge.To == rocketHideoutB2FMap && edge.WarpX == rocketB1FStairsWarpX && edge.WarpY == rocketB1FStairsWarpY)):
		// RocketHideoutB1FDoorCallbackScript (pokered
		// scripts/RocketHideoutB1F.asm) replaces the block at (24,16)/(25,16)
		// between a Door block and a Floor block, keyed on
		// EVENT_BEAT_ROCKET_HIDEOUT_1_TRAINER_4. The elevator lands on the
		// SAME side of that door as the guarding grunt (Rocket5, (28,18)):
		// MEASURED, the live collision grid marks those two tiles solid
		// before the fight and walkable immediately after, with no map
		// reload needed. No item or badge gates the fight itself, so this
		// action has no Requires — it is always performable from here, same
		// as the B4F guards' fightStoryTrainerAt.
		return semanticTransition("red:rocket_b1f_trainer_door", edge), true
	default:
		return gameruntime.Transition{}, false
	}
}

// redRouteTransitionEffectComplete reports that a semantic action's durable
// postcondition already holds, so the edge must use ordinary walking geometry
// instead of pivot privilege. A satisfied Snorlax clear still left
// red:route12_snorlax attached; FindRoute then waived reachability to Route 13's
// north port and offered an unwalkable first hop from the west-side trainer
// pocket (run-4h4isxsvaskt1c7mslvxzsrr6). Gates and PortBypass seams stay
// annotated: they are still the portable description of the edge.
func redRouteTransitionEffectComplete(mem *state.Mem, transition gameruntime.Transition) bool {
	// Route 16's Snorlax action is PortBypass while he is asleep so the west
	// lower road can select the crossing. Once he is gone the pivot must drop:
	// leaving it attached waives port reachability for the upper passage,
	// which still reaches Celadon only by Cut.
	switch transition.ID {
	case "red:route16_snorlax":
		return state.HasEvent(mem, eventBeatRoute16Snorlax)
	case "red:route12_snorlax":
		return state.HasEvent(mem, eventBeatRoute12Snorlax)
	}
	if transition.Gate || transition.PortBypass {
		return false
	}
	switch transition.ID {
	case "red:rocket_b1f_trainer_door":
		return state.HasEvent(mem, eventBeatRocketB1FTrainer4)
	default:
		return false
	}
}

// redRoutePrerequisites attaches adapter-owned transition facts to the concrete
// graph while keeping the routing algorithm generic.
func redRoutePrerequisites(g *world.Graph, romData []byte, mem *state.Mem) world.RoutePrerequisites {
	transitions := make(map[world.Edge]gameruntime.Transition)
	noPivot := make(map[world.Edge][][2]int)
	for _, edges := range g.Edges {
		for _, edge := range edges {
			if transition, ok := redRouteTransitionForEdge(edge); ok {
				// Component-scoped ROM connections retain in-bounds padding bands
				// so actions that truly create a seam (Surf) can own them. Every
				// other semantic action must still use a physically real border
				// port; otherwise an interior Cut/Snorlax/switch action can turn
				// solid padding into an executable map transition.
				// PortBypass alone is not seam creation: Route 9's Cut bridge and
				// the Snorlax clears skip source canExit but still cross the one
				// real band.
				//
				// Gates are different: they constrain whether the edge may be
				// used at all. Skipping them on proven-unwalkable padding leaves
				// those bands as free map-adjacency for mapsConnected, so a
				// Diglett's Cave Hyper Potion restock treated Saffron Mart as a
				// two-hop ErrRouteReplanRequired lure past a completed Fuchsia
				// route (run-aqbnxwh5p4i4hqy3h80mcvc / triage bfda8e7f35489e76).
				if edge.Kind == world.EdgeConnection && !transitionCreatesSeam(transition) && !g.ConnectionExitWalkable(edge) && !transition.Gate {
					continue
				}
				// The Route 23 actions own the three Surf bands only. Neither may
				// claim that it can bridge the disconnected Indigo-side Victory
				// Road exit pocket. Route 23 resets the cave's 2F/3F switch
				// events on load, and the measured exit-side 3F state cannot solve
				// the west switch (#2237). The older reverse-cave helper therefore
				// turned otherwise valid travel into a transition failure on 3F
				// (#2247/#2251/#2252). From the north pocket, Indigo itself, or
				// Victory Road's exit side, leave this edge as ordinary geometry so
				// component routing reports no walking route; Travel's legal
				// fast-travel layer may still bypass the pocket before GoTo runs.
				//
				// League return is stricter than approach: once the player is
				// already south of the Surf bands, the Route 22 Gate warps are
				// ordinary walking and must not inherit Surf/badge requirements.
				curMap, curX, curY := mem.U8(sym.CurMap), mem.U8(sym.XCoord), mem.U8(sym.YCoord)
				switch transition.ID {
				case "red:route23_league_return":
					if !route23LeagueReturnPivotAvailable(g, curMap, curX, curY) {
						continue
					}
				case "red:route23_league_approach":
					if !route23SurfPivotAvailable(g, curMap, curX, curY) {
						continue
					}
				}
				if redRouteTransitionEffectComplete(mem, transition) {
					continue
				}
				transition, ok = withObservedSurfTopology(g, edge, transition)
				if !ok {
					continue
				}
				transition = withObservedVictoryRoadStrength(transition, edge, romData, mem)
				transitions[edge] = transition
				// Wherever a route ENTERS Route 23 in the Indigo pocket (Victory
				// Road 2F's exit door), the Surf-band actions cannot execute from
				// there either. The position checks above only cover a player
				// already standing in the pocket; from 3F's exit-side ladder the
				// route walked out into it and pivoted to the Route 22 Gate
				// (run-jc853qns2lmc109wx2hs96btk "buy 1 SUPER POTION" -> no_route).
				if transition.ID == "red:route23_league_return" || transition.ID == "red:route23_league_approach" {
					noPivot[edge] = route23IndigoPocketTiles(g)
				}
			}
		}
	}
	return world.RoutePrerequisites{
		Transitions:  transitions,
		Capabilities: redRouteCapabilities(romData, mem),
		NoPivotFrom:  noPivot,
	}
}

// route23IndigoPocketTiles are the Route 23 landings of Victory Road 2F's exit
// door: the sealed pocket north of the cave that walks only to Indigo.
func route23IndigoPocketTiles(g *world.Graph) [][2]int {
	var tiles [][2]int
	for _, edge := range g.Edges[victoryRoad2FMap] {
		if edge.Kind != world.EdgeWarp || edge.To != route23Map {
			continue
		}
		if x, y, ok := g.DestWarpTile(edge); ok {
			tiles = append(tiles, [2]int{x, y})
		}
	}
	return tiles
}

func transitionCreatesSeam(t gameruntime.Transition) bool {
	return t.PortBypass && slices.Contains(t.Requires, capCanSurf)
}

// withObservedSurfTopology drops a Surf seam's routing privileges once both
// of its maps are water-decoded. PortBypass skips the source component check
// and treats the landing as unknown because land collision cannot see water;
// a water-decoded pair already models the crossing, and bypassing it lets
// routing join disconnected water bodies (Route 20 is split by Seafoam
// Islands: run-2xj7ziq8p2p2o3siqjhbtm20e1 surfed onto the east half and planned
// the west Cinnabar seam until the connection band was exhausted). ok=false
// means the edge is ordinary geometry: GoTo executes only a first leg, from the
// live map, and Surf is already active whenever that map is water-decoded.
func withObservedSurfTopology(g *world.Graph, edge world.Edge, t gameruntime.Transition) (gameruntime.Transition, bool) {
	if !t.PortBypass || !slices.Contains(t.Requires, capCanSurf) {
		return t, true
	}
	sourceMode, _ := g.MapTraversal(edge.From)
	landingMode, _ := g.MapTraversal(edge.To)
	return t, sourceMode != world.TraversalWater || landingMode != world.TraversalWater
}

// withSurfSeaTopology gives every map joined by a Surf seam its static water
// view while the player can Surf, so routing sees which sea regions actually
// connect instead of treating each Surf landing as an unknown frontier. Maps
// already carrying a live overlay keep it. Without this a Fuchsia -> Pallet
// journey always chose Route 19 -> Route 20 and only discovered Seafoam's split
// on arrival (run-2xj7ziq8p2p2o3siqjhbtm20e1).
func withSurfSeaTopology(g *world.Graph, romData []byte, mem *state.Mem) (*world.Graph, error) {
	if g == nil || mem == nil || !redRouteCapabilities(romData, mem).Has(capCanSurf) {
		return g, nil
	}
	seas := map[uint8]bool{}
	for _, edges := range g.Edges {
		for _, edge := range edges {
			if edge.Kind != world.EdgeConnection {
				continue
			}
			if t, ok := redRouteTransitionForEdge(edge); ok && t.PortBypass && slices.Contains(t.Requires, capCanSurf) {
				seas[edge.From], seas[edge.To] = true, true
			}
		}
	}
	if len(seas) == 0 {
		return g, nil
	}
	provider, err := routingProviderForROM(romData)
	if err != nil {
		return nil, err
	}
	ids := make([]uint8, 0, len(seas))
	for id := range seas {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		if _, overlaid := g.MapTraversal(id); overlaid {
			continue
		}
		spec, err := provider.Grid(id, nil, world.TraversalWater)
		if err != nil {
			return nil, fmt.Errorf("skill: Surf sea topology for map %02x: %w", id, err)
		}
		grid, err := world.GridFromSpec(spec)
		if err != nil {
			return nil, fmt.Errorf("skill: Surf sea topology for map %02x: %w", id, err)
		}
		if g, err = g.WithMapGrid(id, grid); err != nil {
			return nil, err
		}
	}
	return g, nil
}

// ReachableMaps reports which native map IDs GoTo could actually route the
// player to right now, applying the same capability gating GoTo enforces
// during travel (Cut, Surf, Snorlax, badges, story flags, ...). Planners that
// pick a destination without this check can offer a target GoTo will then
// refuse outright (e.g. a Route 12 catch habitat behind an uncleared
// Snorlax), burning a full round on an objective that can never complete.
//
// A nil emu or empty ROM returns (nil, nil): "unknown" rather than "nothing
// reachable", so callers that cannot supply live state keep their prior,
// capability-blind behavior instead of suppressing everything.
func ReachableMaps(m *emu.Emu, romData []byte) (map[uint8]bool, error) {
	if m == nil || len(romData) == 0 {
		return nil, nil
	}
	g, err := routeGraphForROM(romData)
	if err != nil {
		return nil, err
	}
	var mem state.Mem
	state.Snapshot(m, &mem)
	g, err = withGen1StaticRouteTopology(g, romData, &mem)
	if err != nil {
		return nil, err
	}
	prereqs := redRoutePrerequisites(g, romData, &mem)
	cur := mem.U8(sym.CurMap)
	x, y := mem.U8(sym.XCoord), mem.U8(sym.YCoord)

	candidates := map[uint8]bool{cur: true}
	for from, edges := range g.Edges {
		candidates[from] = true
		for _, edge := range edges {
			candidates[edge.To] = true
		}
	}

	reachable := map[uint8]bool{cur: true}
	for mapID := range candidates {
		if reachable[mapID] {
			continue
		}
		if _, err := world.FindRoutePlanAtDestinationWithCapabilities(
			g, cur, mapID, int(x), int(y), -1, -1, nil, prereqs,
		); err == nil || errors.Is(err, world.ErrRouteReplanRequired) {
			// A semantic frontier is executable now even though its post-action
			// component topology must be learned by live re-planning.
			reachable[mapID] = true
		}
	}
	return reachable, nil
}

// GrassHabitatReachable returns a predicate answering, for the live state,
// whether any wild-encounter cell on a map can be routed to with the
// capabilities usable now. Map-level reachability (ReachableMaps) is not
// enough for a catch: Route 23's south gate pocket is an ordinary map arrival
// while all of its grass sits behind Surf and the badge checks, so a catch
// offered there lands the player where Catch can never hunt
// (run-3w50i60f631u41je7v36wsudzt). Maps without encounter cells answer true
// and keep their callers' existing behavior. The predicate is nil when no
// live state is available.
func GrassHabitatReachable(m *emu.Emu, romData []byte) (func(mapID uint8) bool, error) {
	if m == nil || len(romData) == 0 {
		return nil, nil
	}
	g, err := cachedRouteGraph(romData)
	if err != nil {
		return nil, err
	}
	var mem state.Mem
	state.Snapshot(m, &mem)
	if g, err = withGen1StaticRouteTopology(g, romData, &mem); err != nil {
		return nil, err
	}
	prereqs := redRoutePrerequisites(g, romData, &mem)
	cur, x, y := mem.U8(sym.CurMap), int(mem.U8(sym.XCoord)), int(mem.U8(sym.YCoord))
	cache := map[uint8]bool{}
	return func(mapID uint8) bool {
		if ok, seen := cache[mapID]; seen {
			return ok
		}
		ok := grassRouteBlock(g, prereqs, cur, x, y, romData, mapID) == nil
		cache[mapID] = ok
		return ok
	}, nil
}

// CatchHabitatBlock reports why a plain-grass catch cannot reach any encounter
// cell on mapID with the capabilities usable now. A nil error means some cell
// is routable, or the map has no encounter cells. When the grass sits behind a
// semantic gate, the error is the router's RouteBlockedError (missing Surf,
// badge checks, and so on) so the catch is a route prerequisite rather than an
// untyped outcome:blocked that spends the failure-recovery budget.
func CatchHabitatBlock(m *emu.Emu, romData []byte, mapID uint8) error {
	if m == nil || len(romData) == 0 {
		return nil
	}
	g, err := cachedRouteGraph(romData)
	if err != nil {
		return nil
	}
	var mem state.Mem
	state.Snapshot(m, &mem)
	if g, err = withGen1StaticRouteTopology(g, romData, &mem); err != nil {
		return nil
	}
	prereqs := redRoutePrerequisites(g, romData, &mem)
	return grassRouteBlock(g, prereqs, mem.U8(sym.CurMap), int(mem.U8(sym.XCoord)), int(mem.U8(sym.YCoord)), romData, mapID)
}

func grassRoutable(g *world.Graph, prereqs world.RoutePrerequisites, cur uint8, x, y int, romData []byte, mapID uint8) bool {
	return grassRouteBlock(g, prereqs, cur, x, y, romData, mapID) == nil
}

func grassRouteBlock(g *world.Graph, prereqs world.RoutePrerequisites, cur uint8, x, y int, romData []byte, mapID uint8) error {
	grass, grid, err := grassCells(romData, mapID)
	if err != nil || grid == nil || len(grass) == 0 {
		return nil
	}
	comps := world.Components(grid)
	// One representative per component, keyed by both the raw ROM-grid flood
	// and the router's own components: the router's topology overlays
	// (boulders at their ROM homes, opened switch doors) can split one raw
	// component into pockets. Keying on the raw flood alone let an unreachable
	// pocket's cell stand in for the whole cave, so a player standing on an
	// encounter tile was told the habitat had no route (Victory Road 1F,
	// run-ib9smf1mzpcih).
	tried := map[string]bool{}
	var preferred *world.RouteBlockedError
	var fallback error
	for _, c := range grass {
		comp := fmt.Sprint(comps[c.y][c.x], g.StandingComponents(mapID, c.x, c.y))
		if tried[comp] {
			continue
		}
		tried[comp] = true
		steps, err := world.FindRoutePlanAtDestinationWithCapabilities(g, cur, mapID, x, y, c.x, c.y, nil, prereqs)
		if err == nil {
			return nil
		}
		if errors.Is(err, world.ErrRouteReplanRequired) {
			// A replan frontier only makes this habitat's grass reachable when it
			// lands on the habitat's own map: the search may detour through an
			// unrelated Surf seam (Route 14's sealed grass detoured all the way
			// to a Route 2 seam, run-d6dokr184ky81) whose post-action topology
			// says nothing about a pocket that is sealed from every entry.
			if len(steps) > 0 && steps[len(steps)-1].Edge.To == mapID {
				return nil
			}
			if fallback == nil {
				fallback = world.ErrNoRoute
			}
			continue
		}
		var blocked *world.RouteBlockedError
		if errors.As(err, &blocked) {
			preferred = blocked
			continue
		}
		if fallback == nil {
			fallback = err
		}
	}
	if preferred != nil {
		return preferred
	}
	if fallback != nil {
		return fallback
	}
	return world.ErrNoRoute
}
