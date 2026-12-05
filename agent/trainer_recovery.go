package agent

import (
	"errors"
	"fmt"
	"strings"

	"github.com/maestroi/pokepilot/skill"
)

func combatRecoveryObjective(o Objective) Objective {
	base := o
	base.Note = ""
	if base.Kind == KindGoTo || (base.Kind == KindHeal && base.Place != "") {
		// Flee changes only wild-encounter policy. A mandatory trainer cannot
		// be fled, so both journey variants share one combat recovery identity.
		base.Flee = false
	}
	return base
}

func combatLossFailureKey(o Objective) string {
	return failureStorageKey(combatRecoveryObjective(o).Key(), failureModeCombatLoss)
}

func combatRetryReadyKey(o Objective) string {
	return failureStorageKey(combatRecoveryObjective(o).Key(), failureModeCombatRetry)
}

// combatLossFailureName recognizes only typed combat evidence. It deliberately
// does not classify a plain ErrBlackedOut: wild losses and poison wipes are
// logistics outcomes, not proof that the objective is blocked by combat.
//
// Preparation objectives (train/heal) also stay out of combat-loss mode: that
// gate exists to withhold the lost fight until readiness improves. Stamping the
// same marker on the recovery train itself filters the only preparation
// candidate and empties the menu into "nothing is possible from here"
// (run-36loaokprjdtw2j8om666lswgf / triage:e419e12a9a0bc13a).
func combatLossFailureName(o Objective, err error) (string, bool) {
	if err == nil || !combatLossGatesObjective(o) {
		return "", false
	}
	var required *skill.RequiredBattleError
	if errors.As(err, &required) && errors.Is(err, skill.ErrBlackedOut) {
		return combatLossFailureKey(o), true
	}
	if errors.Is(err, skill.ErrTrainerBlackedOut) {
		return combatLossFailureKey(o), true
	}
	return "", false
}

// combatLossGatesObjective reports whether a combat defeat on o should enter
// the fight-withholding combat-loss / combat-retry modes. Preparation work is
// how those modes recover, so it must remain offerable after a grind wipe.
func combatLossGatesObjective(o Objective) bool {
	switch o.Kind {
	case KindTrain, KindHeal:
		return false
	default:
		return true
	}
}

func combatLossRecorded(k *Knowledge, o Objective) bool {
	if k == nil {
		return false
	}
	base := combatRecoveryObjective(o)
	if _, ok := k.Failures[combatLossFailureKey(base)]; ok {
		return true
	}
	// Read-only migration support for structured pre-generic modes.
	if _, ok := k.Failures[legacyTrainerLossStorageKey(base)]; ok {
		return true
	}
	if _, ok := k.Failures[legacyTrainerLossStringKey(base)]; ok {
		return true
	}
	if base.Kind == KindGym && base.Place != "" {
		if _, ok := k.Failures[legacyGymLossStorageKey(string(base.Place))]; ok {
			return true
		}
		if _, ok := k.Failures[legacyGymLossStringKey(string(base.Place))]; ok {
			return true
		}
	}
	return false
}

func mergeCombatRetryFailure(a, b Failure) Failure {
	if b.Times > a.Times || a.Objective == "" {
		return b
	}
	return a
}

// Combat preparation uses a portable party-readiness score rather than
// boss-specific level tables. The strongest three party members contribute
// with diminishing weight, so a solo run can satisfy the target by making its
// one carry substantially stronger while a broader party can improve through
// useful secondary members too.
const maxCombatReadiness = 700 // 4*100 + 2*100 + 1*100

type combatPreparationState struct {
	Current int
	Target  int
	Losses  int
	Active  bool
	// Ceiling is the level above which a member's levels do not count toward
	// Target (0 = uncapped); training must go to a member below it.
	Ceiling int
}

// carryLevelMargin is how far past a challenge's strongest opponent a member's
// levels still count as readiness. Beyond it, more carry levels cannot cover a
// bench the opponent sweeps: run-18kg33tqm1mn5c7umo1adri8m ground an L75
// Dodrio four more levels between League losses while L21/L31 teammates stayed
// fodder, blacking out five times.
const carryLevelMargin = 5

// challengeLevelCeiling is the readiness level ceiling for a challenge profile:
// its strongest opponent plus carryLevelMargin, or 0 when the level is unknown.
func challengeLevelCeiling(p ChallengeReadinessProfile) int {
	top := p.Matchup.MaxLevel
	if top == 0 {
		top = p.MinimumReadiness / 4 // readinessFloorForLevel's inverse
	}
	if top <= 0 {
		return 0
	}
	return top + carryLevelMargin
}

func partyCombatReadiness(obs Observation) int {
	return partyCombatReadinessUnder(obs, 0)
}

// failureReadiness measures the party against one loss's own ceiling.
func failureReadiness(obs Observation, f Failure) int {
	return partyCombatReadinessUnder(obs, f.ReadinessCeiling)
}

// partyCombatReadinessUnder is partyCombatReadiness with each member's level
// clamped to ceiling (0 = uncapped).
func partyCombatReadinessUnder(obs Observation, ceiling int) int {
	var top [3]int
	for _, mon := range obs.Party {
		// Eggs are not combatants. Counting their stored hatch level (often 5)
		// lets a lone lead look "ready" for a quantified combat retry while the
		// actual battler is still under the campaign target
		// (run-36loaokprjdtw2j8om666lswgf: L29 Bayleef + egg == readiness 126).
		if mon.IsEgg || mon.Level == 0 {
			continue
		}
		level := int(mon.Level)
		if ceiling > 0 && level > ceiling {
			level = ceiling
		}
		switch {
		case level > top[0]:
			top[2], top[1], top[0] = top[1], top[0], level
		case level > top[1]:
			top[2], top[1] = top[1], level
		case level > top[2]:
			top[2] = level
		}
	}
	return top[0]*4 + top[1]*2 + top[2]
}

func combatPreparationLevelGain(losses, partyCount int) int {
	if losses < 1 {
		losses = 1
	}
	// A first full combat loss asks for roughly three lead levels of real
	// improvement. Repeated losses escalate by two levels instead of retrying
	// after another token +1/+2 grind. Thin parties get extra margin because
	// they have no healthy fallback when the carry hits a bad matchup.
	levels := 3 + (losses-1)*2
	switch {
	case partyCount <= 1:
		levels += 2
	case partyCount == 2:
		levels++
	}
	if levels > 10 {
		levels = 10
	}
	return levels
}

// stampCombatPreparation sets the loss's readiness target, measured under
// f.ReadinessCeiling when the caller set one.
func stampCombatPreparation(f *Failure, obs Observation) {
	if f == nil {
		return
	}
	baseline := failureReadiness(obs, *f)
	if baseline <= 0 {
		f.ReadinessBaseline, f.ReadinessTarget = 0, 0
		return
	}
	partyCount := 0
	for _, mon := range obs.Party {
		if mon.IsEgg || mon.Level == 0 {
			continue
		}
		partyCount++
	}
	if partyCount == 0 {
		partyCount = obs.PartyCount
	}
	target := baseline + combatPreparationLevelGain(f.Times, partyCount)*4
	if c := f.ReadinessCeiling; c > 0 && target > readinessUnderCeiling(c, partyCount) {
		// The party cannot pay this target under the ceiling (a solo carry
		// already at it): keep the historical uncapped campaign instead of an
		// unreachable one.
		f.ReadinessCeiling = 0
		baseline = partyCombatReadiness(obs)
		target = baseline + combatPreparationLevelGain(f.Times, partyCount)*4
	}
	if target > maxCombatReadiness {
		target = maxCombatReadiness
	}
	f.ReadinessBaseline, f.ReadinessTarget = baseline, target
}

// readinessUnderCeiling is the most readiness partyCount members can reach
// while every level is clamped to ceiling.
func readinessUnderCeiling(ceiling, partyCount int) int {
	weight := 0
	for i, w := range [3]int{4, 2, 1} {
		if i < partyCount {
			weight += w
		}
	}
	return ceiling * weight
}

func combatPreparationFor(k *Knowledge, obs Observation) combatPreparationState {
	state := combatPreparationState{Current: partyCombatReadiness(obs)}
	if k == nil {
		return state
	}
	for storage, failure := range k.Failures {
		_, mode, ok := parseFailureStorageKey(storage)
		if !ok {
			continue
		}
		switch mode {
		case failureModeCombatLoss, legacyFailureModeTrainerLoss, legacyFailureModeGymLoss:
			state.Active = true
			if failure.Times > state.Losses {
				state.Losses = failure.Times
			}
			if failure.ReadinessTarget > state.Target {
				state.Target = failure.ReadinessTarget
				state.Current = failureReadiness(obs, failure)
				state.Ceiling = failure.ReadinessCeiling
			}
		}
	}
	return state
}

// combatPreparationCampaignOpen reports that a recorded combat loss still owes
// party readiness. Only quantified (target-carrying) losses qualify: a legacy
// loss without a target keeps its historical one-material-change behavior.
func combatPreparationCampaignOpen(k *Knowledge, obs Observation) bool {
	prep := combatPreparationFor(k, obs)
	return prep.Active && prep.Target > prep.Current
}

// owesCombatReadiness reports that a recorded combat loss still obligates the
// party to make material progress before the lost fight is re-offered. A
// quantified loss owes readiness while its target is unmet; a legacy loss
// without a target never quantitatively closes, so it keeps its historical
// one-material-change behavior. A quantified loss whose target is met no longer
// owes readiness: the party earned the retry, and the outside-budget grind
// exception must stop firing for it (run-308b846qumo5yw0f80ollii5r kept burning
// a guaranteed zero-level session against a met 493/494 target).
func owesCombatReadiness(k *Knowledge, obs Observation) bool {
	if k == nil {
		return false
	}
	for storage, failure := range k.Failures {
		_, mode, ok := parseFailureStorageKey(storage)
		if !ok {
			continue
		}
		switch mode {
		case failureModeCombatLoss, legacyFailureModeTrainerLoss, legacyFailureModeGymLoss:
		default:
			continue
		}
		if failure.ReadinessTarget == 0 || failure.ReadinessTarget > failureReadiness(obs, failure) {
			return true
		}
	}
	return false
}

// demoteUnreadyCombatRetries returns retry-ready markers whose recorded
// readiness target is still unmet to the combat-loss mode. Retry mode means
// "the party reached its target; test it again", so a marker written while the
// party was below its own target must keep the preparation campaign open
// instead of sending the same party back into a fight it already lost. Older
// builds released the gate as soon as no single bounded training session could
// finish the campaign and persisted that marker with the unmet target intact
// (run-1qtjk6v1dzvfam: Cerulean Gym retried at readiness 179/199). Markers
// without a target stay retry-ready: they are the legacy escape from a
// dead-end habitat and carry no quantitative obligation.
func (k *Knowledge) demoteUnreadyCombatRetries(obs Observation) {
	if k == nil {
		return
	}
	for storage, failure := range k.Failures {
		key, mode, ok := parseFailureStorageKey(storage)
		if !ok || (mode != failureModeCombatRetry && mode != legacyFailureModeGymRetry) {
			continue
		}
		readiness := failureReadiness(obs, failure)
		if failure.ReadinessTarget <= 0 || readiness >= failure.ReadinessTarget {
			continue
		}
		o := key.Objective()
		failure.Objective = o.String()
		failure.Last = fmt.Sprintf(
			"combat preparation still owed after %d loss(es); readiness %d/%d before retry",
			failure.Times, readiness, failure.ReadinessTarget)
		loss := failureStorageKey(combatRecoveryObjective(o).Key(), failureModeCombatLoss)
		// mergeCombatRetryFailure keeps the higher-count record for the same
		// objective, which is also what a fresh loss beside a stale marker needs.
		k.Failures[loss] = mergeCombatRetryFailure(k.Failures[loss], failure)
		delete(k.Failures, storage)
	}
}

// hasCombatLossEvidence reports any typed combat loss not yet cleared by a win,
// including losses already promoted to retry-ready. Done() clears both modes.
func (k *Knowledge) hasCombatLossEvidence() bool {
	if k == nil {
		return false
	}
	for storage := range k.Failures {
		_, mode, ok := parseFailureStorageKey(storage)
		if !ok {
			continue
		}
		switch mode {
		case failureModeCombatLoss, failureModeCombatRetry,
			legacyFailureModeTrainerLoss, legacyFailureModeGymLoss, legacyFailureModeGymRetry:
			return true
		}
	}
	return false
}

// preparationTrainingObjective picks the offered training that can still raise
// readiness: the lead first, unless it is already at the loss's level ceiling,
// in which case the strongest offered member still below it.
func preparationTrainingObjective(obs Observation, offered []Objective, ceiling int) (Objective, bool) {
	below := func(slot int) bool {
		return ceiling == 0 || slot >= len(obs.Party) || int(obs.Party[slot].Level) < ceiling
	}
	if below(0) {
		for _, o := range offered {
			if o.Kind == KindTrain && o.Species == "" && o.Slot == 0 {
				return o, true
			}
		}
	}
	best, bestLevel, found := Objective{}, -1, false
	for _, o := range offered {
		if o.Kind != KindTrain || !below(o.Slot) {
			continue
		}
		level := 0
		if o.Slot < len(obs.Party) {
			level = int(obs.Party[o.Slot].Level)
		}
		if level > bestLevel {
			best, bestLevel, found = o, level, true
		}
	}
	return best, found
}

func combatPreparationNote(k *Knowledge, obs Observation) string {
	state := combatPreparationFor(k, obs)
	if !state.Active {
		return ""
	}
	if state.Target > 0 && state.Ceiling > 0 {
		return fmt.Sprintf("(combat preparation after %d loss(es): readiness %d/%d; levels above L%d do not count, train party members below it; retry remains locked until the target is reached)",
			state.Losses, state.Current, state.Target, state.Ceiling)
	}
	if state.Target > 0 {
		return fmt.Sprintf("(combat preparation after %d loss(es): readiness %d/%d; retry remains locked until the target is reached)",
			state.Losses, state.Current, state.Target)
	}
	return "(combat preparation after a loss: make material party progress before retrying)"
}

// annotateCombatPreparation makes the campaign visible to the chooser. When
// local grinding is not viable it annotates journeys instead of unlocking the
// failed fight, so the planner can deliberately seek a stronger encounter area.
func annotateCombatPreparation(obs Observation, known *Knowledge, out []Objective) []Objective {
	note := combatPreparationNote(known, obs)
	if note == "" {
		return out
	}
	hasTrain := false
	for i := range out {
		switch out[i].Kind {
		case KindTrain, KindTrainer:
			out[i] = appendObjectiveNote(out[i], note)
			if out[i].Kind == KindTrain {
				hasTrain = true
			}
		}
	}
	if hasTrain {
		return out
	}
	for i := range out {
		if out[i].Kind == KindGoTo {
			out[i] = appendObjectiveNote(out[i], "(combat preparation active; no viable local training here, seek stronger encounters before retrying)")
		}
	}
	return out
}

// combatPreparationObjective keeps an active recovery campaign deterministic
// while useful local work exists: heal first when needed, otherwise keep
// training. If the current area cannot train efficiently, return no forced
// choice and let the planner pick a journey using the annotations above.
func combatPreparationObjective(obs Observation, offered []Objective, known *Knowledge) (Objective, bool) {
	state := combatPreparationFor(known, obs)
	preparing := state.Active && !(state.Target > 0 && state.Current >= state.Target)
	// A loss with zero HP-healing stock is a logistics gap training cannot
	// fix: chained fights (no Center between them) can only heal from the bag.
	// It holds even once the readiness target is met — a strong lead still
	// loses the League with an empty bag — so it is not gated on training.
	// Economy offers a bounded healing buy only while stock is below target.
	restock := known.hasCombatLossEvidence() && emergencyHealStock(obs) == 0
	need, counterDue := counterNeedFor(obs, known)
	if !preparing && !restock && !counterDue {
		return Objective{}, false
	}
	if partyHurt(obs) || leadOutOfPP(obs) {
		for _, o := range offered {
			if o.Kind == KindHeal {
				return o, true
			}
		}
	}
	if restock {
		for _, o := range offered {
			if _, ok := hpHealingItems[string(o.Item)]; ok && o.Kind == KindBuy {
				return o, true
			}
		}
	}
	// A lost matchup is fixed by a counter, not by more lead levels.
	if counterDue {
		if o, ok := counterPreparationObjective(obs, offered, known, need); ok {
			return o, true
		}
	}
	if !preparing {
		return Objective{}, false
	}
	if o, ok := preparationTrainingObjective(obs, offered, state.Ceiling); ok {
		return o, true
	}
	if journey, _, ok := bestKnownTrainingJourney(obs, known, offered); ok {
		return journey, true
	}
	return Objective{}, false
}

// promoteCombatLossesToRetryWhere is the only live loss->retry state
// transition. Quantified recovery calls it with a readiness predicate; legacy
// callers can still release their unquantified gates after one material party
// change. Existing retry-ready checkpoint modes are always migrated.
func (k *Knowledge) promoteCombatLossesToRetryWhere(ready func(Failure) bool) {
	if k == nil {
		return
	}
	retries := map[ObjectiveKey]Failure{}
	for storage, f := range k.Failures {
		if key, mode, ok := parseFailureStorageKey(storage); ok {
			switch mode {
			case failureModeCombatLoss, legacyFailureModeTrainerLoss, legacyFailureModeGymLoss:
				if ready != nil && !ready(f) {
					continue
				}
				key = combatRecoveryObjective(key.Objective()).Key()
				retries[key] = mergeCombatRetryFailure(retries[key], f)
				delete(k.Failures, storage)
			case legacyFailureModeGymRetry:
				// Legacy retry-ready state is migrated on sight.
				key = combatRecoveryObjective(key.Objective()).Key()
				retries[key] = mergeCombatRetryFailure(retries[key], f)
				delete(k.Failures, storage)
			}
			continue
		}
		if strings.HasPrefix(storage, legacyGymLossFailurePrefix) {
			if ready != nil && !ready(f) {
				continue
			}
			place := strings.ToLower(strings.TrimPrefix(storage, legacyGymLossFailurePrefix))
			if place != "" {
				key := combatRecoveryObjective(Objective{Kind: KindGym, Place: PlaceID(place)}).Key()
				retries[key] = mergeCombatRetryFailure(retries[key], f)
			}
			delete(k.Failures, storage)
			continue
		}
		if strings.HasPrefix(storage, legacyTrainerLossFailurePrefix) {
			if ready == nil || ready(f) {
				// v4 trainer-loss strings did not persist a structural key. Their
				// historical post-training behavior was simply to release the gate.
				delete(k.Failures, storage)
			}
			continue
		}
		// v4 checkpoints used the generic gym display sentence as the retry key
		// and kept the place only in Last.
		if storage == (Objective{Kind: KindGym}).String() {
			const prefix = "party trained after losing at "
			const suffix = "; retry is due"
			if strings.HasPrefix(f.Last, prefix) && strings.HasSuffix(f.Last, suffix) {
				place := strings.ToLower(strings.TrimSuffix(strings.TrimPrefix(f.Last, prefix), suffix))
				if place != "" {
					key := combatRecoveryObjective(Objective{Kind: KindGym, Place: PlaceID(place)}).Key()
					retries[key] = mergeCombatRetryFailure(retries[key], f)
					delete(k.Failures, storage)
				}
			}
		}
	}
	for key, retry := range retries {
		o := key.Objective()
		retry.Objective = o.String()
		retry.Last = "combat preparation target reached after defeat; retry is due"
		storage := combatRetryReadyKey(o)
		retry = mergeCombatRetryFailure(k.Failures[storage], retry)
		k.Failures[storage] = retry
	}
}

// promoteCombatLossesToRetry is the unconditional escape (training exhausted,
// sealed topology): the readiness target is judged unreachable, so it is
// waived. Keeping it let the next offer's demoteUnreadyCombatRetries lock the
// fight again, and the escape flipped with location: Route 22 (no viable grass)
// offered the Giovanni retry, Viridian (a city, so "not exhausted") withdrew it
// (run-j1lgrfvixz7j1bgxlgsfptofu commuted ~80 rounds). A fresh loss records a
// new target.
func (k *Knowledge) promoteCombatLossesToRetry() {
	k.promoteCombatLossesToRetryWhere(func(Failure) bool { return true })
	if k == nil {
		return
	}
	for storage, f := range k.Failures {
		if _, mode, ok := parseFailureStorageKey(storage); ok && mode == failureModeCombatRetry && f.ReadinessTarget > 0 {
			f.ReadinessTarget = 0
			k.Failures[storage] = f
		}
	}
}

// combatRetryKeys returns retry-ready objectives while honoring legacy
// checkpoint modes. A fresh loss for the same normalized key always wins over
// an older ready marker.
func combatRetryKeys(k *Knowledge) map[ObjectiveKey]bool {
	ready := map[ObjectiveKey]bool{}
	lost := map[ObjectiveKey]bool{}
	if k == nil {
		return ready
	}
	for storage, f := range k.Failures {
		if key, mode, ok := parseFailureStorageKey(storage); ok {
			key = combatRecoveryObjective(key.Objective()).Key()
			switch mode {
			case failureModeCombatRetry, legacyFailureModeGymRetry:
				ready[key] = true
			case failureModeCombatLoss, legacyFailureModeTrainerLoss, legacyFailureModeGymLoss:
				lost[key] = true
			}
			continue
		}
		if strings.HasPrefix(storage, legacyGymLossFailurePrefix) {
			place := strings.ToLower(strings.TrimPrefix(storage, legacyGymLossFailurePrefix))
			if place != "" {
				lost[combatRecoveryObjective(Objective{Kind: KindGym, Place: PlaceID(place)}).Key()] = true
			}
			continue
		}
		if storage == (Objective{Kind: KindGym}).String() {
			const prefix = "party trained after losing at "
			const suffix = "; retry is due"
			if strings.HasPrefix(f.Last, prefix) && strings.HasSuffix(f.Last, suffix) {
				place := strings.ToLower(strings.TrimSuffix(strings.TrimPrefix(f.Last, prefix), suffix))
				if place != "" {
					ready[combatRecoveryObjective(Objective{Kind: KindGym, Place: PlaceID(place)}).Key()] = true
				}
			}
		}
	}
	for key := range lost {
		delete(ready, key)
	}
	return ready
}

// notePartyCombatChange is retained for direct legacy callers/tests; live Run
// uses notePartyCombatResult. Quantified combat losses stay blocked until their
// readiness target is reached; old checkpoints without a target retain the
// historical one-material-change behavior.
func (k *Knowledge) notePartyCombatChange(before, after Observation, execErr error) {
	if k == nil {
		return
	}
	progress := partyCombatAdvanced(before, after) ||
		errors.Is(execErr, skill.ErrTrainProgress) ||
		errors.Is(execErr, ErrTrainingInefficient)
	k.releaseSatisfiedCombatLossGates(after, progress)
}

func (k *Knowledge) releaseSatisfiedCombatLossGates(after Observation, legacyProgress bool) {
	// A loss recorded without a level-ready counter is released once the
	// counter campaign produced one: that is the relevant world change, and
	// its readiness target is waived so the next offer cannot demote it.
	// Levels do not close a coverage gap: while the counter campaign can still
	// act (or local grass can still teach a move), readiness alone must not
	// release it. Every other release path asks the same question; this one
	// skipped it, so a lead that out-levelled the target re-fought a matchup
	// its attacks could not touch (Pikachu into Brock: two blackouts, money
	// halved twice, run-9wlq1vjgzisf2zwhp4s5k2334). Read before the promotion
	// below mutates the failure set.
	holdCoverage := combatPreparationNeedsCoverage(after, k)
	var byCounter []ObjectiveKey
	k.promoteCombatLossesToRetryWhere(func(f Failure) bool {
		if f.CounterGap {
			if key, ok := failureObjectiveKey(f); ok && challengeCounterReady(after, key.Objective()) {
				byCounter = append(byCounter, combatRecoveryObjective(key.Objective()).Key())
				return true
			}
			if holdCoverage {
				return false
			}
		}
		if f.ReadinessTarget > 0 {
			return failureReadiness(after, f) >= f.ReadinessTarget
		}
		return legacyProgress
	})
	for _, key := range byCounter {
		storage := failureStorageKey(key, failureModeCombatRetry)
		if f, ok := k.Failures[storage]; ok {
			f.ReadinessTarget, f.CounterGap = 0, false
			k.Failures[storage] = f
		}
	}
}

func (k *Knowledge) releaseCombatLossGates() {
	k.promoteCombatLossesToRetry()
}

func partyCombatAdvanced(before, after Observation) bool {
	if after.PartyCount > before.PartyCount {
		return true
	}
	return partyMaxLevel(after) > partyMaxLevel(before)
}

func partyMaxLevel(obs Observation) uint8 {
	var max uint8
	for _, mon := range obs.Party {
		if mon.Level > max {
			max = mon.Level
		}
	}
	return max
}

func trainingUnviableHere(obs Observation) bool {
	return obs.Training != nil && obs.Training.Viability == TrainingOutsideBudget
}

func trainingYieldsXP(obs Observation) bool {
	return obs.Training != nil && obs.Training.XPPerEncounter > 0
}

// combatPreparationNeedsCoverage reports that a recorded combat loss still
// lacks adapter-preferred damaging types. Fail-opening that fight because
// local grass is a slow grind just retries an unwinnable matchup.
func combatPreparationNeedsCoverage(obs Observation, known *Knowledge) bool {
	need, ok := counterNeedFor(obs, known)
	if !ok {
		return false
	}
	// An open counter campaign keeps the fight locked while it can act, or
	// while local grass still yields XP (levels can bring new moves). With
	// neither, retrying is the only progress left and the escape stays open.
	return counterCampaignActionable(obs, need) || trainingYieldsXP(obs)
}

// combatPreparationTrainingExhausted reports that the current area cannot
// train and no assessed habitat can advance readiness. When local training is
// outside budget and there are no assessed training areas at all, the agent
// has no known route to the readiness target, so the preparation loop would
// force heal/resupply/reposition forever; promoting the loss to retry is the
// only remaining progress, so that state counts as exhausted. Standing where
// there is no grass (a city commute) is exhausted only when learned areas
// exist and none is selected: otherwise the planner commutes between towns
// forever under a "seek stronger encounters" note it cannot act on
// (run-1asbzwfi9ce9t2mdviheibccoa). With no learned habitat at all the lock
// stays so exploration can find one.
func combatPreparationTrainingExhausted(obs Observation) bool {
	if obs.Training != nil && !trainingUnviableHere(obs) {
		return false
	}
	if len(obs.TrainingAreaChoices) == 0 {
		// Without local grass and with no learned habitat there is nothing
		// measured yet; keep the lock so exploration can find one.
		return obs.Training != nil
	}
	for _, area := range obs.TrainingAreaChoices {
		if area.Selected {
			return false
		}
	}
	return true
}

// ppRecoveryDue reports whether Offer already proved that attacking PP needs
// recovery by constructing a recovery objective.
func ppRecoveryDue(out []Objective) bool {
	for _, o := range out {
		if o.Kind == KindHeal && strings.Contains(o.Note, "lead has no PP") {
			return true
		}
		if o.Kind != KindUseItem {
			continue
		}
		for _, id := range ppRestoreItems {
			if o.Item == id {
				return true
			}
		}
	}
	return false
}

func combatRetryMatchesObjective(ready map[ObjectiveKey]bool, o Objective) bool {
	if ready[combatRecoveryObjective(o).Key()] {
		return true
	}
	// A gym retry may require an ordinary journey back to the gym before the
	// challenge itself is locally offerable.
	if o.Kind == KindGoTo && o.Place != "" {
		return ready[combatRecoveryObjective(Objective{Kind: KindGym, Place: o.Place}).Key()]
	}
	return false
}

// combatRetryDue reports that a retry-ready combat marker matches an offered
// objective, so filterCombatRecoveryBlocked withholds Train on this menu. The
// retryKeys it returns are the markers still in force.
func combatRetryDue(out []Objective, known *Knowledge) (map[ObjectiveKey]bool, bool) {
	retryKeys := combatRetryKeys(known)
	// A quantified loss still in loss mode owes readiness (offer time already
	// demoted unready retries and released met targets). Its campaign outranks
	// any retry marker: combatPreparationObjective keeps steering to training
	// while it is open, so letting an older retry withhold Train deadlocks the
	// two. A stale Pewter Gym retry withheld every Train on Route 2 while a
	// newer Brock loss (recorded under the badge progress objective) kept
	// sending the party back there (run-2j5g11phd8pjw1jajaps727tzj).
	if combatPreparationFor(known, Observation{}).Target > 0 {
		return nil, false
	}
	// A retry withholds further training only while it is actually offered. A
	// marker whose objective is not on the menu cannot be tested now, and must
	// not starve a later combat-loss campaign of its only recovery path.
	for _, o := range out {
		if combatRetryMatchesObjective(retryKeys, o) {
			return retryKeys, true
		}
	}
	return retryKeys, false
}

func filterCombatRecoveryBlocked(out []Objective, known *Knowledge) []Objective {
	retryKeys, retryDue := combatRetryDue(out, known)
	ppDue := ppRecoveryDue(out)
	filtered := make([]Objective, 0, len(out))
	for _, o := range out {
		// Ignore combat-loss markers on preparation objectives, including
		// poisoned checkpoints written before train/heal stopped entering that
		// mode. The fight stays gated; the recovery path must stay executable.
		if combatLossGatesObjective(o) && combatLossRecorded(known, o) {
			continue
		}
		if ppDue && (o.Kind == KindTrain || o.Kind == KindGym) {
			continue
		}
		if retryDue && o.Kind == KindTrain {
			continue
		}
		if combatRetryMatchesObjective(retryKeys, o) {
			o = appendObjectiveNote(o, "(retry due after combat-readiness progress; test the stronger party now)")
		}
		filtered = append(filtered, o)
	}
	return filtered
}
