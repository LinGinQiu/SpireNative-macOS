// Menu state from SpireAdvisor v1.8.0 (MIT, YuuLuo).
package main

import (
	"crypto/sha256"
	"encoding/binary"
	"maps"
)

type rewardSet struct {
	signature map[[3]int]bool
	skipped   map[int]skippedOffer
	relicGen  int
}

type skippedOffer struct {
	token [32]byte
	frame observation
	allow bool
}

type rewardState struct {
	sets       []rewardSet
	pending    int
	hasPending bool
}

func (s rewardState) clone() rewardState {
	sets := make([]rewardSet, len(s.sets))
	for i, set := range s.sets {
		sets[i] = rewardSet{set.signature, maps.Clone(set.skipped), set.relicGen}
	}
	s.sets = sets
	return s
}

func (s *rewardState) current() *rewardSet {
	if len(s.sets) > 0 {
		return &s.sets[len(s.sets)-1]
	}
	return nil
}

func (s *rewardState) sync(f observation) {
	switch f.global(globalKind) {
	case kindReward:
		opts := f.tables[tableOptions]
		signature := make(map[[3]int]bool)
		for i := range opts.count() {
			if opts.at(i, optionKind) == rewardOption {
				signature[[3]int{opts.at(i, optionSeat), opts.at(i, 2), opts.at(i, optionKey)}] = true
			}
		}
		for i := len(s.sets) - 1; i >= 0; i-- {
			subset := true
			for offer := range signature {
				subset = subset && s.sets[i].signature[offer]
			}
			if subset {
				s.sets = s.sets[:i+1]
				return
			}
		}
		s.sets = append(s.sets, rewardSet{signature: signature, skipped: make(map[int]skippedOffer)})
	case kindCardReward, kindCardSelect, kindConfirm, kindBundle:
	default:
		*s = rewardState{}
	}
}

func stateForReward(f observation, relicGen int) [32]byte {
	material := binary.LittleEndian.AppendUint32(nil, uint32(relicGen))
	put := func(value int) {
		material = binary.LittleEndian.AppendUint32(material, uint32(value))
	}
	seat := max(0, f.global(globalActingSeat))
	relics, cards, vars := f.tables[tableRelics], f.tables[tableCards], f.tables[2]
	extra := f.trailer(24, 6)
	variants := make(map[int][][5]int)
	for i := range extra.count() {
		r := extra.at(i, 0)
		variants[r] = append(variants[r], [5]int{extra.at(i, 1), extra.at(i, 2), extra.at(i, 3), extra.at(i, 4), extra.at(i, 5)})
	}
	for i := range relics.count() {
		if relics.at(i, itemZone) == itemOwned && relics.at(i, itemSeat) == seat {
			put(0)
			for _, col := range []int{3, 4, 5, 6} {
				put(relics.at(i, col))
			}
		}
	}
	for i := range cards.count() {
		if cards.at(i, cardZone) != 6 || cards.at(i, 1) != seat {
			continue
		}
		put(1)
		for _, col := range []int{cardID, cardUpgrade, 6, cardEnchant, 13, 15, 17, 3} {
			put(cards.at(i, col))
		}
		offset, count := cards.at(i, 20), cards.at(i, 21)
		if offset < 0 || count < 0 || offset+count > vars.count() {
			count = 0
		}
		put(count)
		for j := offset; j < offset+count; j++ {
			put(vars.at(j, 3))
			put(vars.at(j, 4))
		}
		put(len(variants[i]))
		for _, variant := range variants[i] {
			for _, value := range variant {
				put(value)
			}
		}
	}
	return sha256.Sum256(material)
}

func (s *rewardState) record(f observation, action int, rules *menuRules) {
	s.sync(f)
	acts, opts := f.tables[tableActions], f.tables[tableOptions]
	verb := acts.at(action, actionVerb)
	switch f.global(globalKind) {
	case kindReward:
		if verb == proceed {
			s.hasPending = false
			if set := s.current(); set != nil {
				s.sets = s.sets[:len(s.sets)-1]
			}
			return
		}
		if row, ok := f.optionFor(action, rewardOption); ok {
			key := opts.at(row, optionKey)
			s.hasPending = rules.cardPacks[key]
			s.pending = opts.at(row, 2)
			if key == rules.relic {
				if set := s.current(); set != nil {
					set.relicGen++
				}
			}
		}
	case kindCardReward:
		if !s.hasPending {
			return
		}
		set := s.current()
		if skipsReward(f, action, rules) {
			if set == nil {
				s.sets = append(s.sets, rewardSet{skipped: make(map[int]skippedOffer)})
				set = s.current()
			}
			set.skipped[s.pending] = skippedOffer{token: stateForReward(f, set.relicGen), frame: f}
			s.hasPending = false
		} else if verb == 12 {
			if set != nil {
				delete(set.skipped, s.pending)
			}
			s.hasPending = false
		}
	}
}

func skipsReward(f observation, action int, rules *menuRules) bool {
	acts, opts := f.tables[tableActions], f.tables[tableOptions]
	verb, row := acts.at(action, actionVerb), acts.at(action, actionSrcRow)
	return verb == 10 || (verb == chooseOption && opts.contains(row) &&
		opts.at(row, optionKind) == cardAlt && opts.at(row, optionKey) == rules.skip)
}

func acquiredMutatingRelic(previous, current observation, ids idSet) bool {
	count := func(f observation) map[int]int {
		seat := max(0, f.global(globalActingSeat))
		relics := f.tables[tableRelics]
		sum := make(map[int]int)
		for i := range relics.count() {
			id := relics.at(i, relicID)
			if ids[id] && relics.at(i, itemZone) == itemOwned && relics.at(i, itemSeat) == seat {
				sum[id]++
			}
		}
		return sum
	}
	before := count(previous)
	for relic, amount := range count(current) {
		if amount > before[relic] {
			return true
		}
	}
	return false
}

type rawPreinfer func([]byte, int) (*score, error)

func (s *rewardState) reopen(f observation, rules *menuRules, relicOrder map[int]string,
	mutatingRelics idSet, preinfer rawPreinfer) map[int]string {
	s.sync(f)
	set := s.current()
	if f.global(globalKind) != kindReward || set == nil || len(set.skipped) == 0 {
		return nil
	}
	out := make(map[int]string)
	opts := f.tables[tableOptions]
	state := stateForReward(f, set.relicGen)
	for i := range f.actions {
		row, ok := f.optionFor(i, rewardOption)
		if !ok || !rules.cardPacks[opts.at(row, optionKey)] {
			continue
		}
		pos := opts.at(row, 2)
		if prior, skipped := set.skipped[pos]; skipped {
			if prior.token != state && relicOrder[i] == "" {
				if !acquiredMutatingRelic(prior.frame, f, mutatingRelics) && preinfer != nil {
					payload := rewardObservation(f, prior.frame, rules)
					if candidate, err := readObservation(payload); err == nil {
						if raw, err := preinfer(payload, candidate.actions); err == nil {
							skip := skipsReward(candidate, raw.Actions[0].Row, rules)
							prior.token, prior.allow = state, !skip
							set.skipped[pos] = prior
							if skip {
								out[i] = "preinfer_skip"
							}
							continue
						}
					}
				}
				// A changed offer needs a fresh observation when reconstruction
				// is unavailable or a newly acquired relic changed the cards.
				delete(set.skipped, pos)
			} else if !prior.allow {
				out[i] = "skipped"
			}
		}
	}
	return out
}
