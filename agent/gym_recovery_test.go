package agent

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/maestroi/pokepilot/red/state"
	"github.com/maestroi/pokepilot/skill"
)

func offeredGym(obs Observation, known *Knowledge) (Objective, bool) {
	for _, o := range Offer(obs, known) {
		if o.Kind == KindGym {
			return o, true
		}
	}
	return Objective{}, false
}

func pewterGymObservation() Observation {
	return Observation{GameID: testGameID,
		Map: 0x36, MapName: "PEWTER_GYM", X: 4, Y: 2, PartyCount: 1,
		Party: []PartyMon{{Level: 9, HP: 28, MaxHP: 28}},
	}
}

func hasKind(offered []Objective, kind Kind) bool {
	for _, o := range offered {
		if o.Kind == kind {
			return true
		}
	}
	return false
}

// TestGymLossRequiresTrainingBeforeRechallenge pins the live Brock loop from
// #67: a leader loss followed by a successful walk back must not make the
// unchanged challenge available again. The first attempt is still allowed at
// any level; only evidence from an actual loss creates the recovery gate.
func TestGymLossRequiresTrainingBeforeRechallenge(t *testing.T) {
	pewter := pewterGymObservation()
	known := NewKnowledge(nil)
	known.SawMap(pewter.Map)

	gym, ok := offeredGym(pewter, known)
	if !ok {
		t.Fatal("fresh Pewter Gym: challenge not offered")
	}
	if gym.Place != "pewter gym" {
		t.Fatalf("offered gym Place = %q, want the deterministic gym identity %q", gym.Place, "pewter gym")
	}

	loss := gymOutcomeErr(gym, state.ResultLost)
	if loss == nil {
		t.Fatal("gymOutcomeErr(ResultLost) = nil")
	}
	known.Failed(gym, loss)

	key := combatLossFailureKey(gym)
	if got := known.Failures[key]; got.Times != 1 {
		t.Fatalf("scoped combat failure = %+v, want one generic failure under %q", got, key)
	}
	assertNoLegacyCombatWriterModes(t, known)
	if _, ok := offeredGym(pewter, known); ok {
		t.Fatal("Pewter Gym offered immediately after losing to Brock with unchanged progression")
	}

	// These are the two successful rounds that made the live loop invisible
	// to Run's consecutive-failure guard. Neither changes battle readiness.
	known.Done(Objective{Kind: KindGoTo, Place: "pewter gym"})
	known.Done(Objective{Kind: KindHeal})
	if _, ok := offeredGym(pewter, known); ok {
		t.Fatal("successful travel/heal cleared the Brock loss gate; the commute loop can return")
	}

	// The gate is scoped to the gym that beat the party. A Brock loss must
	// not globally disable a different legal gym challenge.
	cerulean := Observation{GameID: testGameID,
		Map: 0x41, MapName: "CERULEAN_GYM", X: 4, Y: 3, PartyCount: 1,
		Party:  []PartyMon{{Level: 9, HP: 28, MaxHP: 28}},
		Badges: []string{"Boulder"},
	}
	other, ok := offeredGym(cerulean, known)
	if !ok {
		t.Fatal("Brock loss blocked the distinct Cerulean Gym challenge")
	}
	if other.Place != "cerulean gym" {
		t.Fatalf("Cerulean gym Place = %q, want %q", other.Place, "cerulean gym")
	}

	known.Done(Objective{Kind: KindTrain, Level: 11})
	if _, blocked := known.Failures[key]; blocked {
		t.Fatalf("successful training left gym recovery failure %q behind", key)
	}
	ready, ok := offeredGym(pewter, known)
	if !ok {
		t.Fatal("Pewter Gym not re-enabled after a successful training rung")
	}
	if !strings.Contains(ready.Note, "retry due") {
		t.Fatalf("re-enabled gym note = %q, want retry-due fact", ready.Note)
	}
}

// A retry-ready marker withholds Train only while that retry is offered.
// Farm run-37cujg278a7w8s2dlpbnqu2jb kept an early Viridian Center retry
// marker, lost the Champion later, and then ping-ponged between the League
// and its best training area forever because every Train offer was filtered.
func TestUnofferedCombatRetryDoesNotStarveTraining(t *testing.T) {
	known := NewKnowledge(nil)
	heal := Objective{Kind: KindHeal, Place: "viridian pokemon center"}
	known.Failures[combatRetryReadyKey(heal)] = Failure{Objective: heal.String(), Times: 1}
	champion := Objective{Kind: KindProgress, Progress: "league_champion_defeated"}
	known.Failures[combatLossFailureKey(champion)] = Failure{Objective: champion.String(), Times: 1, ReadinessBaseline: 285, ReadinessTarget: 305}

	if !hasKind(filterCombatRecoveryBlocked([]Objective{{Kind: KindTrain, Level: 25}}, known), KindTrain) {
		t.Fatal("an unoffered retry marker blocked Train while combat preparation still needs readiness")
	}
	if !hasKind(filterCombatRecoveryBlocked([]Objective{{Kind: KindTrain, Level: 25}, heal}, known), KindTrain) {
		t.Fatal("an offered stale retry blocked Train while combat preparation still needs readiness")
	}
}

// An open quantified loss outranks an older retry marker even when that retry
// is offered. Combat preparation keeps steering to the training area while the
// loss owes readiness, so withholding Train there ping-ponged Route 2 ↔ Pewter
// for 400 rounds: a Pewter Gym retry was still marked after Brock was lost
// again under the badge progress objective (run-2j5g11phd8pjw1jajaps727tzj,
// triage:11ccda57d2e9ebf7 / triage:f8ffd5ad7a102da2).
func TestOpenCombatLossOutranksOfferedStaleRetry(t *testing.T) {
	known := NewKnowledge(nil)
	gym := Objective{Kind: KindGym, Place: "pewter gym"}
	known.Failures[combatRetryReadyKey(gym)] = Failure{Objective: gym.String(), Times: 1, ReadinessTarget: 76}
	badge := Objective{Kind: KindProgress, Progress: "boulder_badge"}
	known.Failures[combatLossFailureKey(badge)] = Failure{Objective: badge.String(), Times: 1, ReadinessBaseline: 84, ReadinessTarget: 104}

	journey := Objective{Kind: KindGoTo, Place: "pewter gym", Flee: true}
	offered := []Objective{{Kind: KindTrain, Level: 23}, journey}
	out := filterCombatRecoveryBlocked(offered, known)
	if !hasKind(out, KindTrain) {
		t.Fatalf("stale gym retry withheld Train while the Brock loss owes readiness: %+v", out)
	}
	for _, o := range out {
		if strings.Contains(o.Note, "retry due") {
			t.Fatalf("journey advertised a retry while preparation is owed: %+v", o)
		}
	}
	obs := Observation{HasGrass: true, PartyCount: 1, Party: []PartyMon{{Level: 21, HP: 63, MaxHP: 63}}}
	if prep, ok := combatPreparationObjective(obs, out, known); !ok || prep.Kind != KindTrain {
		t.Fatalf("combat preparation = %v %v, want the offered Train", prep, ok)
	}
}

// TestGymRetryDueWithholdsFurtherTraining pins the live runaway shown by the
// spectator run: after Brock had already proved the party too weak, the model
// kept selecting two-level Train rungs until Ivysaur reached L22 while badge
// count stayed zero. One successful rung now creates a mandatory experiment:
// try the gym with the materially changed party before spending another rung.
func TestGymRetryDueWithholdsFurtherTraining(t *testing.T) {
	known := NewKnowledge(nil)
	gym := Objective{Kind: KindGym, Place: "pewter gym"}
	known.Failed(gym, gymOutcomeErr(gym, state.ResultLost))
	known.Done(Objective{Kind: KindTrain, Level: 11})

	out := filterCombatRecoveryBlocked([]Objective{
		{Kind: KindTrain, Level: 13},
		{Kind: KindGoTo, Place: "pewter gym"},
		gym,
	}, known)
	if hasKind(out, KindTrain) {
		t.Fatal("another Train rung remained available while a trained gym retry was due")
	}
	var sawJourney, sawGym bool
	for _, o := range out {
		switch {
		case o.Kind == KindGoTo && o.Place == "pewter gym":
			sawJourney = strings.Contains(o.Note, "retry due")
		case o.Kind == KindGym:
			sawGym = strings.Contains(o.Note, "retry due")
		}
	}
	if !sawJourney || !sawGym {
		t.Fatalf("retry choices missing factual notes: %+v", out)
	}

	// If that retry loses, the scoped loss marker returns. That is evidence
	// the last rung was insufficient, so exactly the normal training path is
	// legal again.
	known.Failed(gym, gymOutcomeErr(gym, state.ResultLost))
	out = filterCombatRecoveryBlocked([]Objective{{Kind: KindTrain, Level: 13}, gym}, known)
	if !hasKind(out, KindTrain) {
		t.Fatal("Train stayed blocked after the due gym retry was attempted and lost")
	}
	if hasKind(out, KindGym) {
		t.Fatal("immediate unchanged gym rechallenge was offered after the retry loss")
	}

	// The next successful rung restores retry-due; a successful gym then
	// consumes the ordinary ready marker through Knowledge.Done.
	known.Done(Objective{Kind: KindTrain, Level: 13})
	if !combatRetryKeys(known)[combatRecoveryObjective(gym).Key()] {
		t.Fatal("second successful rung did not restore gym retry-due state")
	}
	known.Done(gym)
	if combatRetryKeys(known)[combatRecoveryObjective(gym).Key()] {
		t.Fatal("successful gym challenge left stale retry-due state behind")
	}
}

// TestGymRetryUnlocksOnIncidentalLevelGain pins the farm budget loops
// (run-3ex4ylnhn41b6gjkh1bmx37zf, run-3f6s2cuuozqf122q6p4ltmmflz): a starter
// walked Pallet/Viridian/Route 2 after a Brock loss, gained several levels
// from travel encounters, and never unlocked the gym because only
// Knowledge.Done(KindTrain) released the gate. A settled observation whose
// max party level rose is the same material combat-readiness change.
func TestGymRetryUnlocksOnIncidentalLevelGain(t *testing.T) {
	known := NewKnowledge(nil)
	gym := Objective{Kind: KindGym, Place: "pewter gym"}
	known.Failed(gym, gymOutcomeErr(gym, state.ResultLost))

	before := pewterGymObservation()
	after := pewterGymObservation()
	after.Party = []PartyMon{{Level: 10, HP: 30, MaxHP: 30}}
	known.notePartyCombatChange(before, after, nil)

	ready, ok := offeredGym(pewterGymObservation(), known)
	if !ok {
		t.Fatal("Pewter Gym stayed locked after the lead gained a level while traveling")
	}
	if !strings.Contains(ready.Note, "retry due") {
		t.Fatalf("re-enabled gym note = %q, want retry-due fact", ready.Note)
	}
}

// TestGymRetryUnlocksOnPartyGrowth is the catch-side of the same farm loop:
// the strategist tried to "secure a second Pokémon to survive Brock" while
// the gym stayed hidden. Growing the party is combat-readiness, not a commute.
func TestGymRetryUnlocksOnPartyGrowth(t *testing.T) {
	known := NewKnowledge(nil)
	gym := Objective{Kind: KindGym, Place: "pewter gym"}
	known.Failed(gym, gymOutcomeErr(gym, state.ResultLost))

	before := pewterGymObservation()
	after := pewterGymObservation()
	after.PartyCount = 2
	after.Party = []PartyMon{
		{Level: 9, HP: 28, MaxHP: 28},
		{Level: 3, HP: 15, MaxHP: 15},
	}
	known.notePartyCombatChange(before, after, nil)

	if _, ok := offeredGym(pewterGymObservation(), known); !ok {
		t.Fatal("Pewter Gym stayed locked after the party gained a member")
	}
}

// TestGymRetryUnlocksWhenLocalTrainingIsOutsideBudget pins the L22 Charmeleon
// deadlock: local grass cannot deliver a Train session, so the recovery the
// gate demands is unavailable. Offer must fail-open the same retry-due path
// rather than leave only Pallet/Viridian wander on the menu. Standing where
// there is no grass (the Pewter commute) must stay locked so #67 does not
// return.
func TestGymRetryUnlocksWhenLocalTrainingIsOutsideBudget(t *testing.T) {
	known := NewKnowledge(nil)
	gym := Objective{Kind: KindGym, Place: "pewter gym"}
	known.Failed(gym, gymOutcomeErr(gym, state.ResultLost))

	if _, ok := offeredGym(pewterGymObservation(), known); ok {
		t.Fatal("Pewter Gym unlocked in the gym with no grass; the commute loop can return")
	}

	grass := pewterGymObservation()
	grass.HasGrass = true
	grass.Party = []PartyMon{{Level: 22, HP: 65, MaxHP: 65}}
	grass.Training = &TrainingEstimate{
		CurrentLevel: 22, TargetLevel: 24,
		Viability: TrainingOutsideBudget, SessionBudget: 20,
		EstimatedEncounters: 55, XPRemaining: 1567, XPPerEncounter: 29,
	}
	ready, ok := offeredGym(grass, known)
	if !ok {
		t.Fatal("Pewter Gym stayed locked while local training was outside the session budget")
	}
	if !strings.Contains(ready.Note, "retry due") {
		t.Fatalf("re-enabled gym note = %q, want retry-due fact", ready.Note)
	}
	if hasKind(Offer(grass, known), KindTrain) {
		t.Fatal("Train remained available after unviable-area fail-open created a gym retry-due")
	}
}

// TestGymRetryUnlocksOnTrainingInefficientError is the executed form of the
// same evidence: the Train skill refused the area with a typed blockage.
func TestGymRetryUnlocksOnTrainingInefficientError(t *testing.T) {
	known := NewKnowledge(nil)
	gym := Objective{Kind: KindGym, Place: "pewter gym"}
	known.Failed(gym, gymOutcomeErr(gym, state.ResultLost))

	obs := pewterGymObservation()
	err := &TrainingInefficientError{Estimate: TrainingEstimate{Viability: TrainingOutsideBudget, SessionBudget: 20}}
	known.notePartyCombatChange(obs, obs, err)

	if _, ok := offeredGym(obs, known); !ok {
		t.Fatal("Pewter Gym stayed locked after Train proved the current grass cannot recover the party")
	}
}

// TestGymRetryUnlocksOnTrainShortfallProgress pins the live deadlock from a
// spectated run: Ivysaur climbed level 19 -> 28 across eight attempts, one
// level short of every requested target (trainStep offers lead+2, a session
// against an outlevelled map's grass often yields only +1), and Brock was
// never rechallenged because Knowledge.Done(KindTrain) only fires on an
// exact-target hit. A shortfall that still raised the lead's level is real
// evidence the party changed and must open the same gate a full success does.
func TestGymRetryUnlocksOnTrainShortfallProgress(t *testing.T) {
	known := NewKnowledge(nil)
	gym := Objective{Kind: KindGym, Place: "pewter gym"}
	known.Failed(gym, gymOutcomeErr(gym, state.ResultLost))

	train := Objective{Kind: KindTrain, Level: 28}
	shortfall := fmt.Errorf("agent: %s: %w (target 28, ended level 27 after 20 battles)", train, skill.ErrTrainProgress)
	if !errors.Is(shortfall, skill.ErrTrainProgress) {
		t.Fatal("shortfall error does not unwrap to ErrTrainProgress")
	}
	known.Failed(train, shortfall)
	if _, ok := offeredGym(pewterGymObservation(), known); ok {
		t.Fatal("Failed alone must not clear the gym-loss gate: run.go clears it explicitly")
	}

	known.notePartyCombatChange(pewterGymObservation(), pewterGymObservation(), shortfall)

	ready, ok := offeredGym(pewterGymObservation(), known)
	if !ok {
		t.Fatal("Pewter Gym stayed locked after a Train session that raised the lead's level, even though it missed its exact target")
	}
	if !strings.Contains(ready.Note, "retry due") {
		t.Fatalf("re-enabled gym note = %q, want retry-due fact", ready.Note)
	}
}

// TestGymControlFailureDoesNotDemandTraining ensures the recovery gate means
// what it says. A path/menu/control defect is not evidence that the party is
// underpowered, so the same challenge remains available for ordinary recovery
// instead of forcing an unrelated grind.
func TestGymControlFailureDoesNotDemandTraining(t *testing.T) {
	pewter := pewterGymObservation()
	known := NewKnowledge(nil)
	gym, ok := offeredGym(pewter, known)
	if !ok {
		t.Fatal("fresh Pewter Gym: challenge not offered")
	}

	known.Failed(gym, errors.New("agent: beat the gym leader here: skill: Gym: movement blocked"))
	if _, ok := offeredGym(pewter, known); !ok {
		t.Fatal("non-battle gym failure was mistaken for a leader loss and forced training")
	}
}

// TestGymLossGateSurvivesCheckpointMemory proves resume cannot forget either
// half of recovery: the scoped loss before training and the retry-due marker
// after training both use the existing versioned Failure persistence path.
func TestGymLossGateSurvivesCheckpointMemory(t *testing.T) {
	pewter := pewterGymObservation()
	known := NewKnowledge(nil)
	gym, ok := offeredGym(pewter, known)
	if !ok {
		t.Fatal("fresh Pewter Gym: challenge not offered")
	}
	known.Failed(gym, gymOutcomeErr(gym, state.ResultLost))

	dir := t.TempDir()
	statePath := filepath.Join(dir, "round-010-frame-0001234567-gym.state")
	if err := os.WriteFile(statePath, []byte("state-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeMemoryFile(statePath, known, "get stronger before retrying the gym", 0); err != nil {
		t.Fatalf("writeMemoryFile: %v", err)
	}

	resumed := LoadCheckpointMemory(statePath, nil, nil)
	if _, ok := offeredGym(pewter, resumed.Knowledge); ok {
		t.Fatal("checkpoint resume forgot the Brock loss gate")
	}
	resumed.Knowledge.Done(Objective{Kind: KindTrain, Level: 11})
	if _, ok := offeredGym(pewter, resumed.Knowledge); !ok {
		t.Fatal("training did not unlock the resumed gym-loss gate")
	}

	statePath2 := filepath.Join(dir, "round-011-frame-0001234999-gym-ready.state")
	if err := os.WriteFile(statePath2, []byte("state-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeMemoryFile(statePath2, resumed.Knowledge, "retry Brock after training", 0); err != nil {
		t.Fatalf("write retry-ready memory: %v", err)
	}
	ready := LoadCheckpointMemory(statePath2, nil, nil)
	if !combatRetryKeys(ready.Knowledge)[combatRecoveryObjective(gym).Key()] {
		t.Fatal("checkpoint resume forgot the trained gym retry-due state")
	}
	out := filterCombatRecoveryBlocked([]Objective{{Kind: KindTrain, Level: 13}, gym}, ready.Knowledge)
	if hasKind(out, KindTrain) {
		t.Fatal("resumed retry-due state allowed another Train rung")
	}
}

func electricLeadMoves() []Move {
	return []Move{
		{Power: 40, Type: "electric"},
		{Power: 0, Type: "normal"},
		{Power: 40, Type: "normal"},
		{Power: 0, Type: "electric"},
	}
}

// TestGymRetryStaysLockedWithoutCoverage pins run-acduyt1qbev9c: Yellow Pikachu
// lost Brock, Forest grass was "outside_budget" for a +2 session, Offer
// fail-opened the gym, and Train vanished. The planner then spent the IOR on
// flee-travel. Weak grass that still yields XP is a grind path, not proof the
// Electric lead can damage Rock/Ground.
func TestGymRetryStaysLockedWithoutCoverage(t *testing.T) {
	known := NewKnowledge(nil)
	gym := Objective{Kind: KindGym, Place: "pewter gym"}
	known.Failed(gym, gymOutcomeErr(gym, state.ResultLost))

	grass := Observation{
		GameID:     testGameID,
		Map:        0x33,
		MapName:    "VIRIDIAN_FOREST",
		HasGrass:   true,
		PartyCount: 2,
		Party: []PartyMon{
			{Level: 15, HP: 41, MaxHP: 41},
			{Level: 7, HP: 25, MaxHP: 25},
		},
		LeadMoves: electricLeadMoves(),
		Training: &TrainingEstimate{
			CurrentLevel: 15, TargetLevel: 17,
			Viability: TrainingOutsideBudget, SessionBudget: 20,
			EstimatedEncounters: 27, XPRemaining: 1003, XPPerEncounter: 38,
		},
	}
	// Brock's ROM-shaped matchup and the party's real moves (synthetic, so
	// the test stays ROM-free).
	brock := []CatalogChallengeProfile{{Objective: gym.Key(), Readiness: readinessTestMatchup()}}
	grass.ChallengeProfiles = brock
	for i := range grass.Party {
		grass.Party[i].Moves = []PartyMove{{Move: Move{Power: 40, Type: "electric"}, PP: 30}}
	}
	OfferWithEvidence(grass, known)
	if !hasKind(Offer(grass, known), KindTrain) {
		t.Fatal("Train missing on grass that still yields XP")
	}

	inside := pewterGymObservation()
	inside.Party = grass.Party
	inside.PartyCount = grass.PartyCount
	inside.LeadMoves = grass.LeadMoves
	inside.ChallengeProfiles = brock
	if _, ok := offeredGym(inside, known); ok {
		t.Fatal("Pewter Gym fail-opened for an Electric lead with no Rock/Ground coverage")
	}
}
