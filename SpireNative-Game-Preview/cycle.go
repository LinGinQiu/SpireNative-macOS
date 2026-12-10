// CycleBan state transitions ported from SpireAdvisor v1.8.0 (MIT, YuuLuo).
package main

import (
	"maps"
	"slices"
)

type stateKey [32]byte

type cycleStep struct {
	key    stateKey
	action int
}

type cycleStatus struct {
	rows    []int
	banned  bool
	removal bool
	ruleRow *int
}

type cycleState struct {
	room        roomKey
	path        []cycleStep
	bans        map[stateKey][]int
	seenRewards map[stateKey]bool
	openers     map[cycleStep]bool
	rewardPacks int
}

func (s cycleState) clone() cycleState {
	s.path = slices.Clone(s.path)
	s.bans = maps.Clone(s.bans)
	// Ban slices are replaced, never edited in place.
	s.seenRewards = maps.Clone(s.seenRewards)
	s.openers = maps.Clone(s.openers)
	return s
}

func (s *cycleState) record(previous *decision, row int) {
	if previous.architect[row] {
		s.path = nil
		return
	}
	if previous.menu {
		s.path = append(s.path, cycleStep{previous.key, row})
	}
}

func (s *cycleState) observe(f observation, key stateKey, rules *menuRules, role *role) cycleStatus {
	const slots = 6
	var potions []int
	if rules != nil && role.potionDiscard {
		potions = rules.dominatedPotionDiscards(f)
	}
	if s.bans == nil || s.room != f.room {
		*s = cycleState{
			room: f.room, bans: make(map[stateKey][]int),
			seenRewards: make(map[stateKey]bool), openers: make(map[cycleStep]bool),
		}
	}
	if !f.menu() {
		s.path = nil
		s.rewardPacks = 0
		return cycleStatus{rows: potions[:min(slots, len(potions))], banned: len(potions) > 0}
	}
	kind := f.global(globalKind)
	switch kind {
	case kindReward:
		s.rewardPacks = rules.countPacks(f)
	case kindCardReward:
		if len(s.path) > 0 {
			s.openers[s.path[len(s.path)-1]] = true
		}
		if !s.seenRewards[key] {
			s.seenRewards[key] = true
			if len(s.seenRewards) >= 2 {
				for opener := range s.openers {
					s.bans[opener.key] = slices.DeleteFunc(slices.Clone(s.bans[opener.key]), func(row int) bool {
						return row == opener.action
					})
				}
			}
		}
	default:
		s.rewardPacks = 0
	}

	for i, step := range s.path {
		if step.key != key {
			continue
		}
		rows := s.bans[key]
		if len(rows) < slots && !slices.Contains(rows, step.action) {
			s.bans[key] = append(slices.Clone(rows), step.action)
		}
		s.path = s.path[:i]
		break
	}

	loopRows := s.bans[key]
	if row, ok := rules.removal(f); ok && !slices.Contains(loopRows, row) {
		// This checkpoint's removal rule is in free mode. The rule row is
		// reported but stays part of the regular policy distribution.
		rows := appendMasks(slices.Clone(loopRows), potions, row, slots-1)
		return cycleStatus{rows: rows, banned: len(rows) > 0, removal: true, ruleRow: &row}
	}
	rows := rules.commits(f)
	for _, row := range loopRows {
		if !slices.Contains(rows, row) {
			rows = append(rows, row)
		}
	}
	rows = rows[:min(len(rows), slots)]
	if len(rows) >= f.actions {
		return cycleStatus{}
	}
	if kind == kindReward && role.rewardOrder {
		rewardRows := rules.rewardOrder(f, rows)
		if len(rows)+len(rewardRows) < f.actions {
			rows = append(rows, rewardRows[:min(len(rewardRows), slots-len(rows))]...)
		}
	}
	var dominated []int
	switch kind {
	case kindCardReward:
		dominated = rules.rewardAlternatives(f, rows, s.rewardPacks)
	case kindRest:
		dominated = rules.restProceed(f, rows)
	case kindReward:
		dominated = rules.potionBeltWait(f, rows)
	}
	if len(rows)+len(dominated) < f.actions {
		rows = append(rows, dominated[:min(len(dominated), slots-len(rows))]...)
	}
	rows = appendMasks(rows, potions, -1, min(slots, f.actions-1))
	return cycleStatus{rows: rows, banned: len(rows) > 0}
}

func appendMasks(rows, candidates []int, except, capacity int) []int {
	for _, r := range candidates {
		if len(rows) >= capacity {
			break
		}
		if r != except && !slices.Contains(rows, r) {
			rows = append(rows, r)
		}
	}
	return rows[:min(len(rows), capacity)]
}
