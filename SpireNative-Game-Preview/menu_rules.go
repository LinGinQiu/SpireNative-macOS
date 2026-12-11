// Menu policy ported from SpireAdvisor (MIT, YuuLuo).
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
)

type ruleVocab map[string]map[string]int

type idSet map[int]bool

func (v ruleVocab) id(category, value string) int {
	if id, ok := v[category][value]; ok {
		return id
	}
	return -1
}

func (v ruleVocab) set(category string, values ...string) idSet {
	set := make(idSet)
	for _, name := range values {
		if id := v.id(category, name); id >= 0 {
			set[id] = true
		}
	}
	return set
}

type removalCard struct {
	rating int
	class  int
}

type menuRules struct {
	vocab    ruleVocab
	removals map[int]removalCard
	starters map[int]map[int]int
	curses   idSet

	cardPacks, cardRelics, goldRelics, beneficialEnchants, freeRest idSet
	gold, potion, relic, ectoplasm, miniTent, potionBelt            int
	skip, sacrifice, reroll, architect, dialogue                    int
	beltBuckle, delicateFrond, petrifiedToad, entropicBrew          int
}

func loadMenuRules(dir string) (*menuRules, error) {
	vocabBytes, err := os.ReadFile(filepath.Join(dir, "vocab.json"))
	if err != nil {
		return nil, err
	}
	if fmt.Sprintf("%x", sha256.Sum256(vocabBytes)) != "a6a7f3fac51541e404aaca4e13ded146d4f642fa353ca2480e8d37cab1ab4c77" {
		return nil, errors.New("vocabulary differs from the pinned SpireNet v2.1 vocabulary")
	}
	var vocabFile struct {
		Categories map[string]struct{ Entries []string }
	}
	if err := json.Unmarshal(vocabBytes, &vocabFile); err != nil {
		return nil, err
	}
	vocab := make(ruleVocab)
	for category, spec := range vocabFile.Categories {
		indices := make(map[string]int, len(spec.Entries))
		for i, name := range spec.Entries {
			indices[name] = i
		}
		vocab[category] = indices
	}

	ratingBytes, err := os.ReadFile(filepath.Join(dir, "removal-ratings.json"))
	if err != nil {
		return nil, err
	}
	ratingBytes = bytes.ReplaceAll(ratingBytes, []byte("\r\n"), []byte("\n"))
	if fmt.Sprintf("%x", sha256.Sum256(ratingBytes)) != "be6e634ca01eb21aef7b4ce4c874e4f15b515c2486849ac834543658fc93c24f" {
		return nil, errors.New("removal ratings differ from the pinned v1.9.0 release")
	}
	var ratingFile struct {
		Ratings        map[string]int
		Curses         []string
		Strike, Defend map[string][]string
	}
	if err := json.Unmarshal(ratingBytes, &ratingFile); err != nil {
		return nil, err
	}
	curses := vocab.set("card", ratingFile.Curses...)
	starters := make(map[int]map[int]int, len(ratingFile.Strike))
	for character, strikes := range ratingFile.Strike {
		classes := make(map[int]int)
		for id := range vocab.set("card", strikes...) {
			classes[id] = 1
		}
		for id := range vocab.set("card", ratingFile.Defend[character]...) {
			classes[id] = 2
		}
		starters[vocab.id("character", character)] = classes
	}
	cards := make(map[int]removalCard, len(ratingFile.Ratings))
	for name, rating := range ratingFile.Ratings {
		id := vocab.id("card", name)
		if id < 0 || rating < 0 {
			continue
		}
		class := 3
		if curses[id] {
			class = 0
		}
		cards[id] = removalCard{rating, class}
	}

	const rewardType = "enum:RewardType"
	return &menuRules{
		vocab: vocab, removals: cards, starters: starters, curses: curses,
		cardPacks: vocab.set(rewardType, "Card", "SpecialCard"),
		cardRelics: vocab.set("relic", "BOOK_OF_FIVE_RINGS", "LUCKY_FYSH", "MOLTEN_EGG",
			"TOXIC_EGG", "FROZEN_EGG", "FRESNEL_LENS", "LAVA_LAMP", "WING_CHARM"),
		goldRelics: vocab.set("relic", "BOWLER_HAT", "DRAGON_FRUIT"),
		beneficialEnchants: vocab.set("enchantment", "SHARP", "ADROIT", "INSTINCT", "NIMBLE",
			"MOMENTUM", "VIGOROUS", "SOWN", "SWIFT", "CLONE", "INKY", "SLUMBERING_ESSENCE"),
		freeRest:      vocab.set("rest_option", "LIFT", "DIG", "KINDLE", "EVOLVE", "HATCH"),
		gold:          vocab.id(rewardType, "Gold"),
		relic:         vocab.id(rewardType, "Relic"),
		potion:        vocab.id(rewardType, "Potion"),
		ectoplasm:     vocab.id("relic", "ECTOPLASM"),
		miniTent:      vocab.id("relic", "MINIATURE_TENT"),
		potionBelt:    vocab.id("relic", "POTION_BELT"),
		skip:          vocab.id("card_reward_alt", "SKIP"),
		sacrifice:     vocab.id("card_reward_alt", "SACRIFICE"),
		reroll:        vocab.id("card_reward_alt", "REROLL"),
		architect:     vocab.id("event", "THE_ARCHITECT"),
		dialogue:      vocab.id("event_option_key", "THE_ARCHITECT.dialogue"),
		beltBuckle:    vocab.id("relic", "BELT_BUCKLE"),
		delicateFrond: vocab.id("relic", "DELICATE_FROND"),
		petrifiedToad: vocab.id("relic", "PETRIFIED_TOAD"),
		entropicBrew:  vocab.id("potion", "ENTROPIC_BREW"),
	}, nil
}

func (m *menuRules) commits(f observation) []int {
	sub := f.global(globalSubkind)
	if f.global(globalKind) != kindCardSelect || (sub != deckUpgrade && sub != deckEnchant) {
		return nil
	}
	acts, cards := f.tables[tableActions], f.tables[tableCards]
	var rows []int
	for i := range f.actions {
		if acts.at(i, actionVerb) == cancel {
			rows = append(rows, i)
		}
	}
	if sub == deckEnchant && f.global(globalSelectMax) > 1 && f.global(globalSelected) < f.global(globalSelectMax) {
		beneficial := m.beneficialEnchants[f.global(globalEnchant)]
		for i := range cards.count() {
			beneficial = beneficial || (cards.at(i, cardZone) == zonePreview && m.beneficialEnchants[cards.at(i, cardEnchant)])
		}
		if beneficial {
			upgraded := slices.Clone(rows)
			for i := range f.actions {
				if acts.at(i, actionVerb) == confirmSelected {
					upgraded = append(upgraded, i)
				}
			}
			if len(upgraded) < f.actions {
				rows = upgraded
			}
		}
	}
	if len(rows) >= f.actions {
		return nil
	}
	return rows
}

func (m *menuRules) removal(f observation) (int, bool) {
	if f.global(globalKind) != kindCardSelect || f.global(globalSubkind) != deckRemoval || f.global(globalSelectMax) >= 5 {
		return 0, false
	}
	acts, cards := f.tables[tableActions], f.tables[tableCards]
	starters := m.starters[f.tables[tableSeats].at(0, seatCharacter)]
	selected := f.global(globalSelected) < f.global(globalSelectMax)
	best, confirm := -1, -1
	var bestKey []int
	for i := range f.actions {
		verb := acts.at(i, actionVerb)
		if verb == confirmSelected {
			confirm = i
		}
		if !selected || verb != selectCard || acts.at(i, actionSrcTable) != tableCards {
			continue
		}
		r := acts.at(i, actionSrcRow)
		if !cards.contains(r) {
			continue
		}
		id := cards.at(r, cardID)
		upgraded := cards.at(r, cardUpgrade)
		entry, known := m.removals[id]
		if !known {
			entry = removalCard{rating: 3, class: 3}
		} else if class, starter := starters[id]; starter {
			entry.class = class
		}
		if entry.class == 0 {
			upgraded = 0
		}
		rating := 0
		if entry.class == 3 {
			rating = entry.rating
		}
		key := []int{entry.class, rating, upgraded, id}
		if best < 0 || slices.Compare(key, bestKey) < 0 {
			best, bestKey = i, key
		}
	}
	if best >= 0 {
		return best, true
	}
	return confirm, confirm >= 0
}

func (m *menuRules) dominatedPotionDiscards(f observation) []int {
	const usePotion, potionID = 4, 3
	actions, potions := f.tables[tableActions], f.tables[tablePotions]
	var discard []int
	drinkable := make(idSet)
	for i := range f.actions {
		switch actions.at(i, actionVerb) {
		case discardPotion:
			discard = append(discard, i)
		case usePotion:
			row := actions.at(i, actionSrcRow)
			if m.entropicBrew > 0 && actions.at(i, actionSrcTable) == tablePotions &&
				potions.contains(row) && potions.at(row, potionID) == m.entropicBrew {
				drinkable[row] = true
			}
		}
	}
	if len(discard) == 0 || len(discard) == f.actions {
		return nil
	}
	kind := f.global(globalKind)
	inCombat := kind == kindCombat
	if (inCombat && f.ownedRelic(m.beltBuckle)) || (!inCombat && f.ownedRelic(m.delicateFrond)) {
		return nil
	}
	owned := 0
	hasOffer := false
	for i := range potions.count() {
		zone := potions.at(i, itemZone)
		if zone == itemOwned && potions.at(i, itemSeat) == f.global(globalActingSeat) {
			owned++
		}
		hasOffer = hasOffer || zone == itemOffer
	}
	if owned >= f.tables[tableSeats].at(0, seatSlots) {
		if inCombat || kind == kindEvent || f.ownedRelic(m.petrifiedToad) {
			return nil
		}
		if kind == kindReward || kind == kindShop {
			options := f.tables[tableOptions]
			for i := range options.count() {
				hasOffer = hasOffer || options.at(i, optionRefTable) == tablePotions
			}
			if hasOffer {
				return nil
			}
		}
	}
	if len(drinkable) > 1 {
		return nil
	}
	if len(drinkable) == 1 {
		return slices.DeleteFunc(discard, func(row int) bool {
			return actions.at(row, actionSrcTable) != tablePotions || !drinkable[actions.at(row, actionSrcRow)]
		})
	}
	return discard
}

func (m *menuRules) countPacks(f observation) int {
	count := 0
	t := f.tables[tableOptions]
	acting := f.global(globalActingSeat)
	for i := range t.count() {
		seat := t.at(i, optionSeat)
		if t.at(i, optionKind) == rewardOption && t.at(i, optionFlags)&blockedOption == 0 &&
			(seat < 0 || seat == acting) && m.cardPacks[t.at(i, optionKey)] {
			count++
		}
	}
	return count
}

func (m *menuRules) rewardOrder(f observation, excluded []int) []int {
	t := f.tables[tableOptions]
	canGainGold := !f.ownedRelic(m.ectoplasm)
	var cards, gold []int
	waitForCardRelic, waitForGoldRelic := false, false
	for i := range f.actions {
		row, ok := f.optionFor(i, rewardOption)
		if !ok || slices.Contains(excluded, i) {
			continue
		}
		key := t.at(row, optionKey)
		switch {
		case m.cardPacks[key]:
			cards = append(cards, i)
		case key == m.gold && canGainGold:
			gold = append(gold, i)
		case key == m.relic:
			id, offered := f.offeredRelic(row)
			waitForCardRelic = waitForCardRelic || (offered && m.cardRelics[id])
			waitForGoldRelic = waitForGoldRelic || (offered && canGainGold && m.goldRelics[id])
		}
	}
	var rows []int
	if waitForCardRelic {
		rows = append(rows, cards...)
	}
	if waitForGoldRelic {
		rows = append(rows, gold...)
	}
	return rows
}

func (m *menuRules) rewardAlternatives(f observation, excluded []int, packs int) []int {
	var skip, sacrifice []int
	reroll := false
	t := f.tables[tableOptions]
	for i := range f.actions {
		row, ok := f.optionFor(i, cardAlt)
		if !ok || slices.Contains(excluded, i) {
			continue
		}
		switch t.at(row, optionKey) {
		case m.reroll:
			reroll = true
		case m.sacrifice:
			sacrifice = append(sacrifice, i)
		case m.skip:
			skip = append(skip, i)
		}
	}
	var rows []int
	if reroll {
		rows = append(rows, sacrifice...)
	}
	if packs == 1 && (reroll || len(sacrifice) > 0) {
		rows = append(rows, skip...)
	}
	return rows
}

func (m *menuRules) restProceed(f observation, excluded []int) []int {
	if !f.ownedRelic(m.miniTent) {
		return nil
	}
	actions, opts := f.tables[tableActions], f.tables[tableOptions]
	var rows []int
	free := false
	for i := range f.actions {
		if slices.Contains(excluded, i) {
			continue
		}
		if actions.at(i, actionVerb) == proceed {
			rows = append(rows, i)
		}
		if row, ok := f.optionFor(i, restOption); ok && m.freeRest[opts.at(row, optionKey)] {
			free = true
		}
	}
	if free {
		return rows
	}
	return nil
}

func (m *menuRules) potionBeltWait(f observation, excluded []int) []int {
	pots, seats := f.tables[tablePotions], f.tables[tableSeats]
	seat := f.global(globalActingSeat)
	owned := 0
	for i := range pots.count() {
		if pots.at(i, itemZone) == itemOwned && pots.at(i, itemSeat) == seat {
			owned++
		}
	}
	if !seats.contains(seat) || owned < seats.at(seat, seatSlots) {
		return nil
	}
	actions, opts := f.tables[tableActions], f.tables[tableOptions]
	belt := false
	var discard, potion []int
	for i := range f.actions {
		if slices.Contains(excluded, i) {
			continue
		}
		if actions.at(i, actionVerb) == discardPotion {
			discard = append(discard, i)
			continue
		}
		if row, ok := f.optionFor(i, rewardOption); ok {
			switch opts.at(row, optionKey) {
			case m.potion:
				potion = append(potion, i)
			case m.relic:
				id, offered := f.offeredRelic(row)
				belt = belt || (offered && id == m.potionBelt)
			}
		}
	}
	if belt {
		return append(discard, potion...)
	}
	return nil
}

func (m *menuRules) advancesArchitect(f observation, action int) bool {
	if f.global(globalKind) != kindEvent || f.global(globalEvent) != m.architect {
		return false
	}
	row, ok := f.optionFor(action, eventOption)
	return ok && f.tables[tableOptions].at(row, optionKey) == m.dialogue
}
