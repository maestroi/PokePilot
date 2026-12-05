package skill

import (
	"os"
	"testing"

	"github.com/maestroi/pokepilot/world"
)

// TestGrassRoutableUsesRouterComponents pins run-ib9smf1mzpcih (triage
// 0f819d5f188a89b0 / d0587a9e354f7b4f / 1d888e0798e4f2c0): a habitat whose raw
// ROM-grid flood is one component can be split by the router's topology
// overlay (boulders at their ROM homes). The habitat check must not let a
// cell in an unreachable pocket stand in for the whole cave while the player
// stands on a reachable encounter tile of the same map.
func TestGrassRoutableUsesRouterComponents(t *testing.T) {
	romData, err := os.ReadFile(os.Getenv("POKEMON_RED_ROM"))
	if err != nil {
		t.Skipf("no ROM: %v", err)
	}
	g, err := routeGraphForROM(romData)
	if err != nil {
		t.Fatalf("BuildGraph: %v", err)
	}
	if g, err = withROMBoulderHomeTopology(g, romData, nil); err != nil {
		t.Fatalf("boulder-home topology: %v", err)
	}
	// The Victory Road 1F entrance tile the failed run stood on.
	if !grassRoutable(g, world.RoutePrerequisites{}, victoryRoad1FMap, 8, 16, romData, victoryRoad1FMap) {
		t.Fatal("Victory Road 1F encounter cells reported unreachable from (8,16), an encounter tile on the same map")
	}
}
