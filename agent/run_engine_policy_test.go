package agent

import (
	"encoding/json"
	"testing"

	gameruntime "github.com/maestroi/pokepilot/game"
)

func TestRunWatchdogStagnationReplansOnceThenStops(t *testing.T) {
	known := NewKnowledge(nil)
	initial := Observation{Map: 1, X: 1, Y: 1, PartyCount: 1}
	known.SawMap(initial.Map)
	policy := newRunWatchdogPolicy(Budget{StagnationAfter: 2}, initial, known)

	// Keep moving so the dead-position watchdog does not mask stagnation.
	obs := initial
	obs.X = 2
	if got := policy.roundBoundary(2, obs, known, 0, true); got.Stop != StopUnset || got.ReplanReason != "" {
		t.Fatalf("round 2 decision = %+v; want continue", got)
	}
	obs.X = 3
	got := policy.roundBoundary(3, obs, known, 0, true)
	if got.Stop != StopUnset || got.ReplanReason != "stagnation" {
		t.Fatalf("first stagnation decision = %+v; want one strategic replan", got)
	}

	obs.X = 4
	if got := policy.roundBoundary(4, obs, known, 0, true); got.Stop != StopUnset {
		t.Fatalf("round 4 decision = %+v; want grace after replan", got)
	}
	obs.X = 5
	got = policy.roundBoundary(5, obs, known, 0, true)
	if got.Stop != StopStuck || got.Cause != runWatchdogStagnationRecurred {
		t.Fatalf("recurrent stagnation decision = %+v; want StopStuck", got)
	}
}

func TestRunWatchdogMajorProgressResetsStagnationEscalation(t *testing.T) {
	known := NewKnowledge(nil)
	initial := Observation{Map: 1, X: 1, Y: 1, PartyCount: 1}
	known.SawMap(initial.Map)
	policy := newRunWatchdogPolicy(Budget{StagnationAfter: 1}, initial, known)

	obs := initial
	obs.X = 2
	first := policy.roundBoundary(2, obs, known, 0, true)
	if first.ReplanReason != "stagnation" {
		t.Fatalf("first decision = %+v; want stagnation replan", first)
	}

	known.SawMap(2)
	obs.Map, obs.X = 2, 1
	progress := policy.roundBoundary(3, obs, known, 0, true)
	if !progress.MajorProgress || progress.Stop != StopUnset {
		t.Fatalf("progress decision = %+v; want reset", progress)
	}

	obs.X = 2
	again := policy.roundBoundary(4, obs, known, 0, true)
	if again.ReplanReason != "stagnation" || again.Stop != StopUnset {
		t.Fatalf("post-progress decision = %+v; want a fresh replan budget", again)
	}
}

func TestRunWatchdogDexOwnershipResetsStagnationWithFullParty(t *testing.T) {
	known := NewKnowledge(nil)
	initial := Observation{
		Map:          1,
		X:            1,
		Y:            1,
		PartyCount:   6,
		PokedexOwned: []SpeciesID{SpeciesID("bulbasaur")},
	}
	known.SawMap(initial.Map)
	policy := newRunWatchdogPolicy(Budget{StagnationAfter: 1}, initial, known)

	obs := initial
	obs.X = 2
	first := policy.roundBoundary(2, obs, known, 0, true)
	if first.ReplanReason != "stagnation" {
		t.Fatalf("first decision = %+v; want stagnation replan", first)
	}

	// Catching a new species with a full party sends it to storage, so the
	// party dimensions do not change. The owned Dex count is nevertheless
	// real Completionist/Dex progress and must reset the watchdog.
	obs.X = 3
	obs.PokedexOwned = append(obs.PokedexOwned, SpeciesID("pidgey"))
	progress := policy.roundBoundary(3, obs, known, 0, true)
	if !progress.MajorProgress || progress.Stop != StopUnset {
		t.Fatalf("dex progress decision = %+v; want reset", progress)
	}

	obs.X = 4
	again := policy.roundBoundary(4, obs, known, 0, true)
	if again.ReplanReason != "stagnation" || again.Stop != StopUnset {
		t.Fatalf("post-dex-progress decision = %+v; want a fresh replan budget", again)
	}
}

func TestRunWatchdogShortStuckReplansOnceThenStops(t *testing.T) {
	obs := Observation{Map: 1, X: 1, Y: 1, PartyCount: 1}
	policy := newRunWatchdogPolicy(Budget{StuckAfter: 2}, obs, NewKnowledge(nil))

	if got := policy.successfulObjective(obs, obs, true); got.Stop != StopUnset || got.ReplanReason != "" {
		t.Fatalf("first unchanged success = %+v; want continue", got)
	}
	got := policy.successfulObjective(obs, obs, true)
	if got.Stop != StopUnset || got.ReplanReason != "stuck" {
		t.Fatalf("threshold decision = %+v; want strategic replan", got)
	}
	if got := policy.successfulObjective(obs, obs, true); got.Stop != StopUnset {
		t.Fatalf("first post-replan unchanged success = %+v; want continue", got)
	}
	got = policy.successfulObjective(obs, obs, true)
	if got.Stop != StopStuck || got.Cause != runWatchdogShortStuck {
		t.Fatalf("recurrent stuck decision = %+v; want StopStuck", got)
	}
}

// #2619: teaching several TMs in place before a boss is real party change,
// not a stuck loop, even though position/events/party count are unchanged.
func TestRunWatchdogShortStuckCountsMovesetChangeAsProgress(t *testing.T) {
	mon := func(moves ...Move) Observation {
		m := PartyMon{Level: 60}
		for _, mv := range moves {
			m.Moves = append(m.Moves, PartyMove{Move: mv, PP: 10})
		}
		return Observation{Map: 1, X: 1, Y: 1, PartyCount: 1, Party: []PartyMon{m}}
	}
	steps := []Observation{
		mon(Move{Power: 40, Type: "normal"}),
		mon(Move{Power: 40, Type: "normal"}, Move{Power: 120, Type: "normal"}),
		mon(Move{Power: 40, Type: "normal"}, Move{Power: 120, Type: "normal"}, Move{Power: 95, Type: "ice"}),
		mon(Move{Power: 40, Type: "normal"}, Move{Power: 120, Type: "normal"}, Move{Power: 95, Type: "ice"}, Move{Power: 0, Type: "poison"}),
		mon(Move{Power: 90, Type: "electric"}, Move{Power: 120, Type: "normal"}, Move{Power: 95, Type: "ice"}, Move{Power: 0, Type: "poison"}),
	}
	policy := newRunWatchdogPolicy(Budget{StuckAfter: 2}, steps[0], NewKnowledge(nil))
	for i := 1; i < len(steps); i++ {
		if got := policy.successfulObjective(steps[i-1], steps[i], true); got.Stop != StopUnset || got.ReplanReason != "" {
			t.Fatalf("teach %d = %+v; want continue", i, got)
		}
	}
	// PP churn alone is not a moveset change.
	spent := mon(Move{Power: 90, Type: "electric"}, Move{Power: 120, Type: "normal"}, Move{Power: 95, Type: "ice"}, Move{Power: 0, Type: "poison"})
	spent.Party[0].Moves[0].PP = 1
	if !sameProgress(steps[len(steps)-1], spent) {
		t.Fatal("PP-only change counted as progress")
	}
}

// triage 09613d825e25fc2f: out of balls after a missed catch, the run sold
// surplus one stack per objective in one mart tile to afford a restock. Each
// sale changes the bag; six in a row must not trip the short stuck watchdog.
func TestRunWatchdogShortStuckCountsBagChangeAsProgress(t *testing.T) {
	bag := []Item{{"tm34", 1}, {"tm28", 1}, {"tm11", 1}, {"nugget", 1}, {"tm21", 1}, {"rare candy", 1}}
	at := func(items []Item) Observation {
		return Observation{Map: 152, X: 2, Y: 5, PartyCount: 2, Bag: append([]Item(nil), items...)}
	}
	policy := newRunWatchdogPolicy(Budget{StuckAfter: 3}, at(bag), NewKnowledge(nil))
	for i := 1; i <= len(bag); i++ {
		if got := policy.successfulObjective(at(bag[i-1:]), at(bag[i:]), true); got.Stop != StopUnset || got.ReplanReason != "" {
			t.Fatalf("sale %d = %+v; want continue", i, got)
		}
	}
	if !sameProgress(at(bag), at(bag)) {
		t.Fatal("identical bag counted as progress")
	}
}

func TestRunFailurePolicyStrategicFailureReplansOncePerStructuredState(t *testing.T) {
	policy := newRunFailurePolicy(3)
	obj := Objective{Kind: KindGoTo, Place: "route 1"}
	result := ObjectiveResult{
		Objective: obj,
		Outcome:   OutcomeBlocked,
		Failure: &gameruntime.Failure{
			Class:       gameruntime.FailureClassBlocked,
			Cause:       "menu_stuck",
			Recoverable: true,
		},
		Final: Observation{Map: 1, X: 2, Y: 3},
	}

	first := policy.recoverable(obj, result, true, 0)
	if first.Stop != StopUnset || first.ReplanReason != "objective_failed" || !first.Recovered {
		t.Fatalf("first failure = %+v; want recovered strategic replan", first)
	}
	second := policy.recoverable(obj, result, true, 0)
	if second.Stop != StopFailed {
		t.Fatalf("same structured failure = %+v; want StopFailed", second)
	}
}

func TestRunFailurePolicyRoutePrerequisiteDoesNotSpendFailureBudget(t *testing.T) {
	policy := newRunFailurePolicy(2)
	obj := Objective{Kind: KindGoTo, Place: "fuchsia city"}
	result := ObjectiveResult{
		Objective: obj,
		Outcome:   OutcomeBlocked,
		Failure: &gameruntime.Failure{
			Class:       gameruntime.FailureClassBlocked,
			Cause:       "route_prerequisite_missing",
			Context:     []string{"can_clear_snorlax"},
			Recoverable: true,
		},
		Final: Observation{Map: 0x06, X: 10, Y: 12},
	}

	// The same typed route gate may be rediscovered while the planner is
	// switching objectives or while deterministic prerequisite recovery is
	// becoming available. It must never exhaust the generic failure budget.
	for i := 0; i < 5; i++ {
		got := policy.recoverable(obj, result, true, 0)
		if got.Stop != StopUnset || got.ReplanReason != "objective_failed" || !got.Recovered {
			t.Fatalf("route prerequisite attempt %d = %+v; want recovered strategic replan", i+1, got)
		}
	}

	// A real controller/navigation failure still starts and consumes the normal
	// bounded failure policy; route-gate discovery did not poison that budget.
	mechanical := result
	mechanical.Failure = &gameruntime.Failure{
		Class:       gameruntime.FailureClassBlocked,
		Cause:       "menu_stuck",
		Recoverable: true,
	}
	if got := policy.recoverable(obj, mechanical, true, 0); got.Stop != StopUnset || !got.Recovered {
		t.Fatalf("first mechanical failure after route gates = %+v; want recovered", got)
	}
	if got := policy.recoverable(obj, mechanical, true, 0); got.Stop != StopFailed {
		t.Fatalf("repeated mechanical failure = %+v; want StopFailed", got)
	}
}

func TestRunFailurePolicyTrainingInefficientDoesNotSpendFailureBudget(t *testing.T) {
	policy := newRunFailurePolicy(2)
	obj := Objective{Kind: KindTrain, Species: SpeciesID("venusaur"), Level: 55}
	result := ObjectiveResult{
		Objective: obj,
		Outcome:   OutcomeBlocked,
		Failure: &gameruntime.Failure{
			Class:       gameruntime.FailureClassBlocked,
			Cause:       "training_inefficient_area",
			Recoverable: true,
		},
		Final: Observation{Map: 0x23, X: 7, Y: 6},
	}

	for i := 0; i < 5; i++ {
		got := policy.recoverable(obj, result, true, 0)
		if got.Stop != StopUnset || got.ReplanReason != "objective_failed" || !got.Recovered {
			t.Fatalf("training-area rejection %d = %+v; want recovered strategic replan", i+1, got)
		}
	}

	mechanical := result
	mechanical.Failure = &gameruntime.Failure{
		Class:       gameruntime.FailureClassBlocked,
		Cause:       "menu_stuck",
		Recoverable: true,
	}
	if got := policy.recoverable(obj, mechanical, true, 0); got.Stop != StopUnset || !got.Recovered {
		t.Fatalf("first mechanical failure after training rejections = %+v; want recovered", got)
	}
	if got := policy.recoverable(obj, mechanical, true, 0); got.Stop != StopFailed {
		t.Fatalf("repeated mechanical failure = %+v; want StopFailed", got)
	}
}

func TestRunFailurePolicyConsecutiveFailuresAndSuccessReset(t *testing.T) {
	policy := newRunFailurePolicy(2)
	firstObj := Objective{Kind: KindGoTo, Place: "route 1"}
	secondObj := Objective{Kind: KindGoTo, Place: "route 2"}
	first := ObjectiveResult{
		Objective: firstObj,
		Outcome:   OutcomeBlocked,
		Failure: &gameruntime.Failure{
			Class:       gameruntime.FailureClassBlocked,
			Cause:       "blocked_a",
			Recoverable: true,
		},
		Final: Observation{Map: 1},
	}
	second := ObjectiveResult{
		Objective: secondObj,
		Outcome:   OutcomeBlocked,
		Failure: &gameruntime.Failure{
			Class:       gameruntime.FailureClassBlocked,
			Cause:       "blocked_b",
			Recoverable: true,
		},
		Final: Observation{Map: 2},
	}

	if got := policy.recoverable(firstObj, first, false, 0); got.Stop != StopUnset || !got.Recovered {
		t.Fatalf("first failure = %+v; want recovered", got)
	}
	policy.success()
	if got := policy.recoverable(secondObj, second, false, 0); got.Stop != StopUnset || !got.Recovered {
		t.Fatalf("failure after success = %+v; success should reset streak", got)
	}
	if got := policy.recoverable(firstObj, first, false, 0); got.Stop != StopFailed {
		t.Fatalf("second consecutive failure = %+v; want StopFailed at budget", got)
	}
}

func TestRunFailurePolicyTrainingRetreatUsesLevelStreak(t *testing.T) {
	policy := newRunFailurePolicy(2)
	obj := Objective{Kind: KindTrain, Species: SpeciesID("pikachu"), Level: 10}
	result := ObjectiveResult{
		Objective: obj,
		Outcome:   OutcomeBlocked,
		Failure: &gameruntime.Failure{
			Class:       gameruntime.FailureClassBlocked,
			Cause:       "train_retreat",
			Recoverable: true,
		},
	}

	if got := policy.recoverable(obj, result, false, 7); got.Stop != StopUnset || !got.Recovered {
		t.Fatalf("first retreat = %+v; want recovered", got)
	}
	if got := policy.recoverable(obj, result, false, 8); got.Stop != StopUnset || !got.Recovered {
		t.Fatalf("retreat after level gain = %+v; want streak reset", got)
	}
	if got := policy.recoverable(obj, result, false, 8); got.Stop != StopFailed {
		t.Fatalf("same-level retreat = %+v; want StopFailed at streak budget", got)
	}
}

func TestRunFailurePolicyRouteReplanExhaustionDoesNotSpendFailureBudget(t *testing.T) {
	policy := newRunFailurePolicy(2)
	obj := Objective{Kind: KindGoTo, Place: "viridian city"}
	result := ObjectiveResult{
		Objective: obj,
		Outcome:   OutcomeBlocked,
		Failure: &gameruntime.Failure{
			Class:       gameruntime.FailureClassBlocked,
			Cause:       "route_replan_exhausted",
			Recoverable: true,
		},
		Final: Observation{Location: "cinnabar island", X: 11, Y: 12, Controllable: true},
	}

	for i := 0; i < 5; i++ {
		got := policy.recoverable(obj, result, true, 0)
		if got.Stop != StopUnset || !got.Recovered || got.ReplanReason != "objective_failed" {
			t.Fatalf("route replan exhaustion %d = %+v; want recoverable strategic replan without fatal-budget spend", i+1, got)
		}
	}
}

func TestRunFailurePolicyNavigationStallDoesNotSpendFailureBudget(t *testing.T) {
	policy := newRunFailurePolicy(2)
	obj := Objective{Kind: KindGoTo, Place: "fuchsia city", Flee: true}
	result := ObjectiveResult{
		Objective: obj,
		Outcome:   OutcomeBlocked,
		Failure: &gameruntime.Failure{
			Class:       gameruntime.FailureClassBlocked,
			Cause:       "navigation_stalled",
			Recoverable: true,
		},
		Final: Observation{Location: "victory road 2f", Map: 0xC2, X: 23, Y: 8, Controllable: true},
	}

	for i := 0; i < 5; i++ {
		got := policy.recoverable(obj, result, true, 0)
		if got.Stop != StopUnset || !got.Recovered || got.ReplanReason != "objective_failed" {
			t.Fatalf("navigation stall %d = %+v; want recoverable strategic replan without fatal-budget spend", i+1, got)
		}
	}
}

func TestRouteReplanExhaustionStillUsesSameStateQuarantine(t *testing.T) {
	failed := Objective{Kind: KindGoTo, Place: "viridian city"}
	other := Objective{Kind: KindGoTo, Place: "fuchsia city"}
	obs := Observation{Location: "cinnabar island", X: 11, Y: 12, Controllable: true}
	policy := newRunFailurePolicy(2)
	result := ObjectiveResult{
		Objective: failed,
		Outcome:   OutcomeBlocked,
		Failure: &gameruntime.Failure{
			Class:       gameruntime.FailureClassBlocked,
			Cause:       "route_replan_exhausted",
			Recoverable: true,
		},
		Final: obs,
	}
	policy.record(result)

	got := policy.filter(obs, []Objective{failed, other})
	if len(got) != 1 || got[0].Key() != other.Key() {
		t.Fatalf("same-state route exhaustion filter = %+v, want only alternate objective", got)
	}

	moved := obs
	moved.X++
	got = policy.filter(moved, []Objective{failed, other})
	if len(got) != 2 {
		t.Fatalf("movement did not release route-search quarantine: %+v", got)
	}
}

func TestRunFailurePolicyPlanningMissesDoNotSpendFailureBudget(t *testing.T) {
	tests := []struct {
		name  string
		obj   Objective
		cause string
	}{
		{name: "no route", obj: Objective{Kind: KindGoTo, Place: "fuchsia good rod house"}, cause: "no_route"},
		{name: "no path", obj: Objective{Kind: KindGoTo, Place: "fuchsia good rod house"}, cause: "no_path"},
		{name: "transition execution", obj: Objective{Kind: KindBuy, Item: "full restore", Qty: 1}, cause: "transition_execution_failed"},
		{name: "local talk unavailable", obj: Objective{Kind: KindTalk, Location: "pewter pokemon center", X: 3, Y: 1}, cause: "no_dialogue"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			policy := newRunFailurePolicy(2)
			result := ObjectiveResult{
				Objective: tc.obj,
				Outcome:   OutcomeBlocked,
				Failure: &gameruntime.Failure{
					Class:       gameruntime.FailureClassBlocked,
					Cause:       tc.cause,
					Recoverable: true,
				},
				Final: Observation{Location: "victory road 2f", Map: 0xC2, X: 23, Y: 8, Controllable: true},
			}
			for i := 0; i < 5; i++ {
				got := policy.recoverable(tc.obj, result, true, 0)
				if got.Stop != StopUnset || !got.Recovered || got.ReplanReason != "objective_failed" {
					t.Fatalf("%s attempt %d = %+v; want recoverable strategic replan without fatal-budget spend", tc.cause, i+1, got)
				}
			}
		})
	}
}

func TestNoRouteQuarantinesBothTravelPoliciesAcrossMovement(t *testing.T) {
	failed := Objective{Kind: KindGoTo, Place: "fuchsia good rod house"}
	sibling := failed
	sibling.Flee = true
	other := Objective{Kind: KindGoTo, Place: "pewter city"}
	obs := Observation{
		Location:     "route 2",
		Map:          0x0D,
		X:            8,
		Y:            71,
		Controllable: true,
		Badges:       []string{"Boulder"},
	}
	policy := newRunFailurePolicy(2)
	result := ObjectiveResult{
		Objective: failed,
		Outcome:   OutcomeBlocked,
		Failure: &gameruntime.Failure{
			Class:       gameruntime.FailureClassBlocked,
			Cause:       "no_route",
			Recoverable: true,
		},
		Final: obs,
	}
	policy.record(result)

	got := policy.filter(obs, []Objective{failed, sibling, other})
	if len(got) != 1 || got[0].Key() != other.Key() {
		t.Fatalf("same-state no-route filter = %+v, want only alternate objective", got)
	}

	moved := obs
	moved.X++
	moved.Y--
	got = policy.filter(moved, []Objective{failed, sibling, other})
	if len(got) != 1 || got[0].Key() != other.Key() {
		t.Fatalf("movement resurrected no-route journey: %+v", got)
	}

	progressed := moved
	progressed.Badges = append(progressed.Badges, "Cascade")
	got = policy.filter(progressed, []Objective{failed, sibling, other})
	if len(got) != 3 {
		t.Fatalf("route-state progress did not release no-route quarantine: %+v", got)
	}
}

func TestNoDialogueTalkQuarantineSurvivesApproachMovement(t *testing.T) {
	failed := Objective{Kind: KindTalk, Location: "pewter pokemon center", X: 7, Y: 3}
	other := Objective{Kind: KindGoTo, Place: "pewter city"}
	obs := Observation{Location: "pewter pokemon center", Map: 0x3A, X: 3, Y: 3, Controllable: true}
	policy := newRunFailurePolicy(2)
	result := ObjectiveResult{
		Objective: failed,
		Outcome:   OutcomeBlocked,
		Failure: &gameruntime.Failure{
			Class:       gameruntime.FailureClassBlocked,
			Cause:       "no_dialogue",
			Recoverable: true,
		},
		Final: obs,
	}
	policy.record(result)

	moved := obs
	moved.X, moved.Y = 6, 3
	got := policy.filter(moved, []Objective{failed, other})
	if len(got) != 1 || got[0].Key() != other.Key() {
		t.Fatalf("approach movement resurrected failed Talk: %+v", got)
	}

	elsewhere := moved
	elsewhere.Location = "pewter city"
	elsewhere.Map = 0x02
	got = policy.filter(elsewhere, []Objective{failed, other})
	if len(got) != 2 {
		t.Fatalf("location change did not release Talk quarantine: %+v", got)
	}
}

func TestNoDialogueTalkNeverFailsOpenAsOnlyCandidate(t *testing.T) {
	failed := Objective{Kind: KindTalk, Location: "viridian pokemon center", X: 10, Y: 5}
	obs := Observation{Location: "viridian pokemon center", Map: 0x29, X: 9, Y: 5, Controllable: true}
	policy := newRunFailurePolicy(2)
	policy.record(ObjectiveResult{
		Objective: failed,
		Outcome:   OutcomeBlocked,
		Failure: &gameruntime.Failure{
			Class:       gameruntime.FailureClassBlocked,
			Cause:       "no_dialogue",
			Recoverable: true,
		},
		Final: obs,
	})

	if got := policy.filter(obs, []Objective{failed}); len(got) != 0 {
		t.Fatalf("sole no-dialogue Talk failed open: %+v", got)
	}

	changed := obs
	changed.Location = "viridian city"
	changed.Map = 0x01
	got := policy.filter(changed, []Objective{failed})
	if len(got) != 1 || got[0].Key() != failed.Key() {
		t.Fatalf("location change did not release no-dialogue quarantine: %+v", got)
	}
}

func TestNoDialogueTalkDoesNotDisplaceSoftFailOpenFallback(t *testing.T) {
	talk := Objective{Kind: KindTalk, Location: "pewter pokemon center", X: 7, Y: 3}
	travel := Objective{Kind: KindGoTo, Place: "route 3"}
	obs := Observation{
		Location:     "pewter pokemon center",
		Map:          0x3A,
		X:            3,
		Y:            3,
		Controllable: true,
		Badges:       []string{"Boulder"},
	}
	policy := newRunFailurePolicy(2)
	policy.record(ObjectiveResult{
		Objective: talk,
		Outcome:   OutcomeBlocked,
		Failure: &gameruntime.Failure{
			Class:       gameruntime.FailureClassBlocked,
			Cause:       "no_dialogue",
			Recoverable: true,
		},
		Final: obs,
	})
	policy.record(ObjectiveResult{
		Objective: travel,
		Outcome:   OutcomeBlocked,
		Failure: &gameruntime.Failure{
			Class:       gameruntime.FailureClassBlocked,
			Cause:       "route_replan_exhausted",
			Recoverable: true,
		},
		Final: obs,
	})

	got := policy.filter(obs, []Objective{talk, travel})
	if len(got) != 1 || got[0].Key() != travel.Key() {
		t.Fatalf("mixed hard/soft quarantine fallback = %+v, want only soft travel retry", got)
	}
}

// Deploys drain and resume runs far more often than the stagnation threshold;
// the stagnant-round count must survive the checkpoint knowledge round trip.
func TestRunWatchdogStagnationSurvivesResume(t *testing.T) {
	known := NewKnowledge(nil)
	initial := Observation{Map: 1, X: 1, Y: 1, PartyCount: 1}
	known.SawMap(initial.Map)
	policy := newRunWatchdogPolicy(Budget{StagnationAfter: 4}, initial, known)
	obs := initial
	for round := 2; round <= 4; round++ {
		obs.X = uint8(round)
		if got := policy.roundBoundary(round, obs, known, 0, false); got.Stop != StopUnset {
			t.Fatalf("round %d stopped early: %+v", round, got)
		}
	}

	data, err := encodeMemoryFile(known, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	var mem memoryFile
	if err := json.Unmarshal(data, &mem); err != nil {
		t.Fatal(err)
	}
	resumed := NewKnowledge(nil)
	resumed.restore(mem)

	// Rounds restart at 1 after a resume; three stagnant rounds carry over.
	policy = newRunWatchdogPolicy(Budget{StagnationAfter: 4}, obs, resumed)
	obs.X = 9
	if got := policy.roundBoundary(2, obs, resumed, 0, false); got.Stop != StopStuck {
		t.Fatalf("resumed stagnation decision = %+v; want StopStuck", got)
	}

	// Real progress on the resumed state still resets the carried count.
	policy = newRunWatchdogPolicy(Budget{StagnationAfter: 4}, Observation{Map: 1, PartyCount: 2}, resumed)
	if got := policy.roundBoundary(2, Observation{Map: 1, X: 3, PartyCount: 2}, resumed, 0, false); got.Stop != StopUnset {
		t.Fatalf("progress after resume still stopped: %+v", got)
	}
}

// Gen2 Elite Four rooms share one trainer stand and a zero legacy Map, and
// report victories only through Story. Four League wins in a row must not
// trip the short stuck watchdog (run-zzrclw1r60a8g).
func TestRunWatchdogCountsAdapterStoryAndLocation(t *testing.T) {
	policy := newRunWatchdogPolicy(Budget{StuckAfter: 1}, Observation{}, NewKnowledge(nil))
	before := Observation{Location: "bruno-room", X: 5, Y: 8, Story: gameruntime.ProgressState{{ID: "karen"}}}
	after := before
	after.Story = gameruntime.ProgressState{{ID: "karen", Complete: true}}
	if got := policy.successfulObjective(before, after, false); got.Stop != StopUnset {
		t.Fatalf("Story change counted as no progress: %+v", got)
	}
	moved := before
	moved.Location = "karen-room"
	if sameProgress(before, moved) {
		t.Fatal("Location change counted as no progress")
	}
	if !sameProgress(before, before) {
		t.Fatal("identical observation counted as progress")
	}
}
