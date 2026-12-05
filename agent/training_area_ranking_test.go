package agent

import "testing"

func testTrainingAreaAssessment(place PlaceID, location LocationID, encounters, travel, recovery int, method TrainingMethod, viability TrainingViability) TrainingAreaAssessment {
	assessment := TrainingAreaAssessment{
		Place: place, Location: location, Routable: true, RecoveryKnown: true,
		TravelCost: travel, RecoveryCost: recovery,
		Estimate: TrainingEstimate{
			CurrentLevel: 20, TargetLevel: 22, XPRemaining: 1000,
			XPPerEncounter: 200, EstimatedEncounters: encounters,
			SessionBudget: trainSessionBattleBudget, Viability: viability, Method: method,
		},
	}
	if method == TrainingSwitch {
		assessment.Estimate.CarryLevel = 35
	}
	finalizeTrainingAreaCost(&assessment)
	return assessment
}

func TestTrainingAreaRankingRejectsUnsafeHighXPArea(t *testing.T) {
	unsafe := testTrainingAreaAssessment("victory road", "victory", 2, 50, 100, TrainingDirect, TrainingOutsideBudget)
	unsafe.Estimate.XPPerEncounter = 900
	safe := testTrainingAreaAssessment("route 15", "route15", 5, 100, 100, TrainingDirect, TrainingViable)

	ranked := rankTrainingAreaAssessments([]TrainingAreaAssessment{unsafe, safe}, false)
	if len(ranked) != 2 || ranked[0].Place != "route 15" || !ranked[0].Selected {
		t.Fatalf("ranking = %+v, want safe viable area selected", ranked)
	}
	if ranked[1].Selected {
		t.Fatalf("unsafe area was selected: %+v", ranked[1])
	}
}

func TestTrainingAreaRankingBalancesXPAgainstTravelAndRecovery(t *testing.T) {
	near := testTrainingAreaAssessment("near grass", "near", 6, 50, 100, TrainingDirect, TrainingViable)
	better := testTrainingAreaAssessment("better grass", "better", 3, 150, 100, TrainingDirect, TrainingViable)

	ranked := rankTrainingAreaAssessments([]TrainingAreaAssessment{near, better}, false)
	if ranked[0].Place != "better grass" || !ranked[0].Selected {
		t.Fatalf("ranking = %+v, want materially better XP area to justify extra travel", ranked)
	}
	if ranked[0].TotalCost >= ranked[1].TotalCost {
		t.Fatalf("costs = %+v, expected selected area to have lower total cost", ranked)
	}
}

func TestTrainingAreaRankingAccountsForSwitchTrainingCost(t *testing.T) {
	direct := testTrainingAreaAssessment("direct grass", "direct", 4, 100, 100, TrainingDirect, TrainingViable)
	switching := testTrainingAreaAssessment("switch grass", "switch", 4, 100, 100, TrainingSwitch, TrainingViable)

	ranked := rankTrainingAreaAssessments([]TrainingAreaAssessment{switching, direct}, false)
	if ranked[0].Place != "direct grass" {
		t.Fatalf("ranking = %+v, want direct area to win otherwise-equal switch overhead", ranked)
	}
}

func TestTrainingAreaRankingPenalizesMissingRecoveryHub(t *testing.T) {
	safeHub := testTrainingAreaAssessment("with center", "hub", 4, 100, 100, TrainingDirect, TrainingViable)
	noHub := testTrainingAreaAssessment("no center", "remote", 4, 50, 0, TrainingDirect, TrainingViable)
	noHub.RecoveryKnown = false
	finalizeTrainingAreaCost(&noHub)

	ranked := rankTrainingAreaAssessments([]TrainingAreaAssessment{noHub, safeHub}, false)
	if ranked[0].Place != "with center" {
		t.Fatalf("ranking = %+v, want sustainable area with known recovery", ranked)
	}
}

func TestTrainingAreaRankingTieBreaksDeterministically(t *testing.T) {
	zeta := testTrainingAreaAssessment("zeta", "z", 4, 100, 100, TrainingDirect, TrainingViable)
	alpha := testTrainingAreaAssessment("alpha", "a", 4, 100, 100, TrainingDirect, TrainingViable)

	ranked := rankTrainingAreaAssessments([]TrainingAreaAssessment{zeta, alpha}, false)
	if ranked[0].Place != "alpha" || !ranked[0].Selected {
		t.Fatalf("ranking = %+v, want alphabetical deterministic tie-break", ranked)
	}
}

func TestBestKnownTrainingPlaceUsesDynamicSelectedAssessment(t *testing.T) {
	current := LocationID("current")
	legacyHigh := LocationID("legacy-high")
	exactBest := LocationID("exact-best")
	known := NewKnowledge(&KnowledgeTopology{Adjacency: map[LocationID][]LocationID{
		current:    {legacyHigh, exactBest},
		legacyHigh: {current},
		exactBest:  {current},
	}})
	known.TrainingAreas[legacyHigh] = TrainingAreaKnowledge{
		Location: legacyHigh, Place: "legacy high", MinLevel: 35, MaxLevel: 40,
	}
	known.TrainingAreas[exactBest] = TrainingAreaKnowledge{
		Location: exactBest, Place: "exact best", MinLevel: 20, MaxLevel: 24,
	}
	estimate := TrainingEstimate{
		CurrentLevel: 20, TargetLevel: 22, XPPerEncounter: 300,
		EstimatedEncounters: 3, SessionBudget: 20, Viability: TrainingViable, Method: TrainingDirect,
	}
	obs := Observation{
		Location: PlaceID(current),
		Party:    []PartyMon{{Species: "testmon", Level: 20, HP: 50, MaxHP: 50}},
		TrainingAreaChoices: []TrainingAreaAssessment{{
			Place: "exact best", Location: exactBest, Selected: true, Routable: true,
			TravelCost: 100, RecoveryCost: 100, TotalCost: 450, Estimate: estimate,
		}},
	}
	choice, ok := bestKnownTrainingPlace(obs, known, []string{"legacy high", "exact best"}, ObjectiveCatalog{})
	if !ok {
		t.Fatal("no training choice")
	}
	if choice.Area.Place != "exact best" || choice.Estimate == nil {
		t.Fatalf("choice = %+v, want exact dynamic selection", choice)
	}
}

func TestTrainingAreaTargetTracksCombatReadinessGap(t *testing.T) {
	obs := Observation{
		PartyCount: 1,
		Party:      []PartyMon{{Species: "testmon", Level: 20, HP: 50, MaxHP: 50}},
	}
	known := NewKnowledge(nil)
	challenge := Objective{Kind: KindGym, Place: "test gym"}
	known.Failures[combatLossFailureKey(challenge)] = Failure{
		Objective: challenge.String(), Times: 1,
		ReadinessBaseline: 80, ReadinessTarget: 100,
	}
	if got := trainingAreaTargetLevel(obs, known); got != 25 {
		t.Fatalf("target level = %d, want 25 to close readiness 80->100", got)
	}
}

// An adapter assessment that measured an area as outside the training budget
// must veto the legacy level heuristic; otherwise preparation keeps routing to
// a habitat that offers no training on arrival and the run ping-pongs.
func TestBestKnownTrainingPlaceRespectsUnviableAssessment(t *testing.T) {
	current := LocationID("current")
	weak := LocationID("weak")
	known := NewKnowledge(&KnowledgeTopology{Adjacency: map[LocationID][]LocationID{
		current: {weak},
		weak:    {current},
	}})
	known.TrainingAreas[weak] = TrainingAreaKnowledge{Location: weak, Place: "weak route", MinLevel: 2, MaxLevel: 5}
	obs := Observation{
		Location: PlaceID(current),
		Party:    []PartyMon{{Species: "testmon", Level: 13, HP: 36, MaxHP: 37}},
		TrainingAreaChoices: []TrainingAreaAssessment{{
			Place: "weak route", Location: weak, Routable: true,
			Estimate: TrainingEstimate{
				CurrentLevel: 13, TargetLevel: 15, XPPerEncounter: 26, EstimatedEncounters: 22,
				SessionBudget: 20, Viability: TrainingOutsideBudget, Method: TrainingDirect,
			},
		}},
	}
	if choice, ok := bestKnownTrainingPlace(obs, known, []string{"weak route"}, ObjectiveCatalog{}); ok {
		t.Fatalf("choice = %+v, want none: adapter measured the only area outside budget", choice)
	}
}

// triage:1eeeb6df3daa9ca2 (run-27l863dhbtx8t2pctslx95xedx): an L17 Koffing owed
// readiness after Brock losses. Every habitat near Pewter was outside the
// campaign budget for the full target, yet each still delivered a level per
// session, so Train was offered on arrival. The town ranking rejected them
// anyway, judged preparation exhausted, waived the target and promoted the
// fight; the retry then withheld Train on Route 2 and the planner commuted for
// 400 rounds. An area is usable exactly when arriving would offer Train.
func TestTrainingAreaRankingKeepsExecutableCampaignBand(t *testing.T) {
	forest := testTrainingAreaAssessment("viridian forest", "viridian forest", 222, 300, 400, TrainingDirect, TrainingOutsideBudget)
	forest.Estimate.XPPerEncounter, forest.Estimate.NextLevelEncounters = 37, 6
	stalled := testTrainingAreaAssessment("route 1", "route 1", 374, 700, 200, TrainingDirect, TrainingOutsideBudget)
	stalled.Estimate.XPPerEncounter, stalled.Estimate.NextLevelEncounters = 22, trainSessionBattleCeiling+1
	areas := []TrainingAreaAssessment{stalled, forest}

	if ranked := rankTrainingAreaAssessments(areas, false); ranked[0].Selected || ranked[1].Selected {
		t.Fatalf("without an owed campaign an outside-budget band was selected: %+v", ranked)
	}
	ranked := rankTrainingAreaAssessments(areas, true)
	if ranked[0].Place != "viridian forest" || !ranked[0].Selected || ranked[1].Selected {
		t.Fatalf("campaign ranking = %+v, want the session-executable band selected", ranked)
	}
	if combatPreparationTrainingExhausted(Observation{TrainingAreaChoices: ranked}) {
		t.Fatal("a town with an executable campaign band judged preparation exhausted")
	}

	viable := testTrainingAreaAssessment("route 2", "route 2", 40, 900, 200, TrainingDirect, TrainingViable)
	if ranked := rankTrainingAreaAssessments(append(areas, viable), true); ranked[0].Place != "route 2" {
		t.Fatalf("campaign ranking = %+v, want an in-budget area ahead of a multi-session band", ranked)
	}
}
