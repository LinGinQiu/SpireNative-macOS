// Deterministic UXGuard rules from SpireAdvisor (MIT, YuuLuo).
package main

import (
	"maps"
	"slices"
)

type guardRules struct {
	trial, shopPotion, sozu, entropic, buckle, frond, toad int
	mirrorPrompt, chipPrompt, fiddle                       int
	discardRelics, discardCards                            idSet
	potionEvents, potionRelics                             idSet
	enemyPowers, playerPowers, handDamage, keepPlaying     idSet
	counterRelics, mutatingRelics                          idSet
	relicNames                                             map[int]string
}

func newGuardRules(v ruleVocab) *guardRules {
	powers := func(names ...string) idSet {
		result := v.set("power", names...)
		for _, name := range names {
			if id := v.id("power", name+"_POWER"); id >= 0 {
				result[id] = true
			}
		}
		return result
	}
	relicNames := make(map[int]string)
	for name, id := range v["relic"] {
		relicNames[id] = name
	}
	return &guardRules{
		trial:      v.id("event_option_key", "TRIAL.pages.REJECT.options.DOUBLE_DOWN"),
		shopPotion: v.id("shop_section", "POTION"), sozu: v.id("relic", "SOZU"),
		entropic: v.id("potion", "ENTROPIC_BREW"), buckle: v.id("relic", "BELT_BUCKLE"),
		frond: v.id("relic", "DELICATE_FROND"), toad: v.id("relic", "PETRIFIED_TOAD"),
		mirrorPrompt:  v.id("prompt_key", "relics/DOLLYS_MIRROR.selectionScreenPrompt"),
		chipPrompt:    v.id("prompt_key", "relics/GAMBLING_CHIP.selectionScreenPrompt"),
		fiddle:        v.id("relic", "FIDDLE"),
		discardRelics: v.set("relic", "TINGSHA", "TOUGH_BANDAGES"),
		discardCards:  v.set("card", "REFLEX", "TACTICIAN"),
		potionEvents: v.set("event_option_key",
			"DROWNING_BEACON.pages.INITIAL.options.BOTTLE", "ENDLESS_CONVEYOR.pages.ALL.options.SUSPICIOUS_CONDIMENT",
			"POTION_COURIER.pages.INITIAL.options.GRAB_POTIONS", "POTION_COURIER.pages.INITIAL.options.RANSACK",
			"THE_LEGENDS_WERE_TRUE.pages.INITIAL.options.SLOWLY_FIND_AN_EXIT",
			"WAR_HISTORIAN_REPY.pages.INITIAL.options.UNLOCK_CHEST", "WELLSPRING.pages.INITIAL.options.BOTTLE",
			"WHISPERING_HOLLOW.pages.INITIAL.options.GOLD", "WUPPY_IN_TROUBLE.pages.INITIAL.options.IGNORE"),
		potionRelics: v.set("relic", "ALCHEMICAL_COFFER", "CAULDRON", "LOST_COFFER", "NEOWS_SACRIFICE", "PHIAL_HOLSTER"),
		enemyPowers: powers("ADAPTABLE", "REATTACH", "ILLUSION", "INFESTED", "STOCK", "DIE_FOR_YOU",
			"STEAM_ERUPTION", "EXPLOSIVE", "MAGIC_BOMB", "BUFFER", "INTANGIBLE", "SLIPPERY", "HARDENED_SHELL",
			"HARD_TO_KILL", "SANDPIT", "HEIST", "SWIPE", "REVIVE", "UNAWAKENED"),
		playerPowers: powers("POISON", "CONSTRICT", "DOOM", "DEMISE", "DISINTEGRATION", "TAINTED", "SANDPIT",
			"INSATIABLE_DOMINION", "MAGIC_BOMB", "COMBUST", "BRUTALITY", "PLAGUE", "BLASPHEMY", "STRANGLE",
			"QUIETUS", "UNDERWORLD", "GRAVITY", "THE_GAMBIT"),
		handDamage: v.set("card", "BAD_LUCK", "BECKON", "BURN", "DEBT", "DECAY", "INFECTION", "REGRET", "TOXIC", "WITHER"),
		keepPlaying: v.set("card", "ALCHEMIZE", "FEED", "GENETIC_ALGORITHM", "HAND_OF_GREED", "NOT_YET", "SPOILS_MAP",
			"SPUR", "THE_HUNT", "WISH", "BANDAGE_UP", "BITE", "REAPER", "SELF_REPAIR", "LESSON_LEARNED",
			"RITUAL_DAGGER", "THE_SCYTHE", "BRIGHTEST_FLAME", "PROTECTOR", "SACRIFICE", "SHOW_OFF", "GOOPY",
			"MAD_SCIENCE", "FORBIDDEN_GRIMOIRE", "ROYALTIES"),
		counterRelics: v.set("relic", "BOOK_OF_FIVE_RINGS", "NUNCHAKU", "PEN_NIB", "IRON_CLUB", "TUNING_FORK",
			"BYRDPIP", "PAELS_LEGION", "RAZOR_TOOTH", "JOSS_PAPER", "INK_BOTTLE", "SUNDIAL", "HAPPY_FLOWER",
			"INCENSE_BURNER", "BIRD_FACED_URN", "FAKE_HAPPY_FLOWER", "PENDULUM", "POLLINOUS_CORE", "GALACTIC_DUST"),
		mutatingRelics: v.set("relic", "MOLTEN_EGG", "TOXIC_EGG", "FROZEN_EGG", "FRESNEL_LENS", "GLITTER",
			"SILKEN_TRESS", "WING_CHARM", "SILVER_CRUCIBLE", "LAVA_LAMP", "LASTING_CANDY", "PAELS_WING"),
		relicNames: relicNames,
	}
}

type shopGuard struct {
	bought        map[int]int
	beforeBuy     map[int]int
	pendingPotion int
}

func (s shopGuard) clone() shopGuard {
	s.bought = maps.Clone(s.bought)
	// beforeBuy is an immutable slot snapshot.
	return s
}

func (f observation) potionSlots() map[int]int {
	pots := f.tables[tablePotions]
	owned := make(map[int]int)
	for i := range pots.count() {
		if pots.at(i, itemZone) == itemOwned && pots.at(i, itemSeat) == max(0, f.global(globalActingSeat)) {
			owned[pots.at(i, 2)] = pots.at(i, 3)
		}
	}
	return owned
}

func (s *shopGuard) sync(f observation) {
	if f.global(globalKind) == kindMap {
		*s = shopGuard{}
		return
	}
	owned := f.potionSlots()
	if s.beforeBuy != nil {
		added := make(map[int]int)
		matched := make(map[int]int)
		for slot, id := range owned {
			if _, existed := s.beforeBuy[slot]; !existed {
				added[slot] = id
				if id == s.pendingPotion {
					matched[slot] = id
				}
			}
		}
		if s.bought == nil {
			s.bought = make(map[int]int)
		}
		if len(matched) > 0 {
			added = matched
		}
		maps.Copy(s.bought, added)
		s.beforeBuy = nil
	}
	for slot, id := range s.bought {
		if current, present := owned[slot]; !present || current != id {
			delete(s.bought, slot)
		}
	}
}

func (g *guardRules) isShopPotion(opts rowTable, row int) bool {
	return opts.at(row, optionKind) == 4 &&
		(opts.at(row, optionKey) == g.shopPotion || opts.at(row, optionRefTable) == tablePotions)
}

func (g *guardRules) recordShop(state *shopGuard, f observation, row int) {
	if f.global(globalKind) != kindShop {
		return
	}
	state.sync(f)
	acts, opts, pots := f.tables[tableActions], f.tables[tableOptions], f.tables[tablePotions]
	i := acts.at(row, actionSrcRow)
	if acts.at(row, actionVerb) != chooseOption || !opts.contains(i) || !g.isShopPotion(opts, i) {
		return
	}
	state.beforeBuy = f.potionSlots()
	state.pendingPotion = -1
	ref := opts.at(i, optionRefRow)
	if opts.at(i, optionRefTable) == tablePotions && pots.contains(ref) {
		state.pendingPotion = pots.at(ref, 3)
	}
}

func (f observation) optionRelics(row int, visit func(id int, wax bool)) {
	opts, relics, refs := f.tables[tableOptions], f.tables[tableRelics], f.tables[13]
	r := opts.at(row, optionRefRow)
	if opts.at(row, optionRefTable) == tableRelics && relics.contains(r) {
		visit(relics.at(r, relicID), relics.at(r, 6)&2 != 0)
		return
	}
	start, count := opts.at(row, 12), opts.at(row, 13)
	if start < 0 || count <= 0 || start >= refs.count() {
		return
	}
	for i := start; i < min(start+count, refs.count()); i++ {
		if refs.at(i, 2) == 2 {
			visit(refs.at(i, 3), false)
		}
	}
}

func (g *guardRules) rewardBans(f observation, rules *menuRules) map[int]string {
	if f.global(globalKind) != kindReward {
		return nil
	}
	opts, acts := f.tables[tableOptions], f.tables[tableActions]
	var cardRows, goldRows []int
	cardRelic, goldRelic := "", ""
	admitsGold := !f.ownedRelic(rules.ectoplasm)
	for i := range f.actions {
		row := acts.at(i, actionSrcRow)
		if acts.at(i, actionVerb) != chooseOption || !opts.contains(row) ||
			opts.at(row, optionKind) != rewardOption || opts.at(row, optionFlags)&1 != 0 {
			continue
		}
		switch key := opts.at(row, optionKey); {
		case rules.cardPacks[key]:
			cardRows = append(cardRows, i)
		case key == rules.gold && admitsGold:
			goldRows = append(goldRows, i)
		case key == rules.relic:
			f.optionRelics(row, func(id int, wax bool) {
				name := g.relicNames[id]
				if wax {
					name += "_WAX"
				}
				if cardRelic == "" && rules.cardRelics[id] {
					cardRelic = name
				}
				if goldRelic == "" && admitsGold && rules.goldRelics[id] {
					goldRelic = name
				}
			})
		}
	}
	out := make(map[int]string)
	if cardRelic != "" {
		for _, row := range cardRows {
			out[row] = cardRelic
		}
	}
	if goldRelic != "" {
		for _, row := range goldRows {
			out[row] = goldRelic
		}
	}
	return out
}

func (g *guardRules) eventGrantsPotion(f observation) bool {
	opts, acts := f.tables[tableOptions], f.tables[tableActions]
	clickable := make(idSet)
	for i := range f.actions {
		if acts.at(i, actionVerb) == chooseOption {
			clickable[acts.at(i, actionSrcRow)] = true
		}
	}
	for i := range opts.count() {
		if opts.at(i, optionKind) != eventOption || opts.at(i, optionFlags)&33 != 0 ||
			(len(clickable) > 0 && !clickable[i]) {
			continue
		}
		if g.potionEvents[opts.at(i, optionKey)] {
			return true
		}
		hasPotion := false
		f.optionRelics(i, func(id int, _ bool) { hasPotion = hasPotion || g.potionRelics[id] })
		if hasPotion {
			return true
		}
	}
	return false
}

func (g *guardRules) potionBans(f observation, rules *menuRules, shop shopGuard) map[int]string {
	acts, opts, pots := f.tables[tableActions], f.tables[tableOptions], f.tables[tablePotions]
	var discard []int
	for i := range f.actions {
		if acts.at(i, actionVerb) == discardPotion {
			discard = append(discard, i)
		}
	}
	if len(discard) == 0 {
		return nil
	}
	kind := f.global(globalKind)
	owned := f.potionSlots()
	slots := f.tables[tableSeats].at(0, seatSlots)
	full := slots > 0 && len(owned) >= slots
	sozu := f.ownedRelic(g.sozu)
	victory := kind == kindEvent && f.global(globalEvent) == rules.architect
	exempt := !victory && ((kind == kindCombat && f.ownedRelic(g.buckle)) ||
		(kind != kindCombat && (f.ownedRelic(g.frond) || (full && f.ownedRelic(g.toad)))))
	if exempt && kind != kindShop {
		return nil
	}
	entropic := make(idSet)
	if !sozu {
		for i := range f.actions {
			row := acts.at(i, actionSrcRow)
			if acts.at(i, actionVerb) == 4 && pots.contains(row) && pots.at(row, 3) == g.entropic {
				entropic[row] = true
			}
		}
	}
	reason := ""
	switch kind {
	case kindCombat:
		reason = "combat"
	case kindMap:
		reason = "map"
	case kindRest:
		reason = "rest"
	case kindReward:
		hasPotion := false
		for i := range opts.count() {
			hasPotion = hasPotion || (opts.at(i, optionKind) == rewardOption && opts.at(i, optionKey) == rules.potion)
		}
		if !hasPotion || (slots > 0 && !full) || sozu {
			reason = "reward"
		}
	case kindShop:
		affordable := false
		for i := range opts.count() {
			affordable = affordable || (g.isShopPotion(opts, i) && opts.at(i, optionFlags)&24 == 24)
		}
		if !exempt && !(full && !sozu && affordable) {
			reason = "shop_no_buy"
		}
	case kindEvent:
		if victory {
			reason = "event_post_victory"
		} else if f.global(33)&4 != 0 || !full || sozu || !g.eventGrantsPotion(f) {
			reason = "event_no_potion"
		}
	}
	out := make(map[int]string)
	for _, i := range discard {
		row := acts.at(i, actionSrcRow)
		if kind == kindShop && pots.contains(row) {
			if _, bought := shop.bought[pots.at(row, 2)]; bought {
				out[i] = "shop_bought_here"
				continue
			}
		}
		canDrink := len(entropic) >= 2 || (len(entropic) == 1 && pots.contains(row) && !entropic[row])
		if reason != "" && (!canDrink || victory) {
			out[i] = reason
		}
	}
	return out
}

func (g *guardRules) lethalPoison(f observation) (int, bool) {
	const creatures, powers = 3, 4
	const endTurn, hand, draw = 1, 1, 2
	acts, mobs, buffs := f.tables[tableActions], f.tables[creatures], f.tables[powers]
	end := -1
	for i := range f.actions {
		if acts.at(i, actionVerb) == endTurn {
			end = i
			break
		}
	}
	if end < 0 {
		return 0, false
	}
	enemy := false
	for i := range mobs.count() {
		if mobs.at(i, 1) < 0 && mobs.at(i, 8) != 0 {
			hp := mobs.at(i, 4)
			if hp <= 0 || mobs.at(i, 15) < hp {
				return 0, false
			}
			enemy = true
		}
	}
	if !enemy {
		return 0, false
	}
	for i := range buffs.count() {
		owner, power := buffs.at(i, 0), buffs.at(i, 1)
		if !mobs.contains(owner) {
			continue
		}
		if (mobs.at(owner, 1) < 0 && g.enemyPowers[power]) ||
			(mobs.at(owner, 1) >= 0 && mobs.at(owner, 8) != 0 && g.playerPowers[power]) {
			return 0, false
		}
	}
	relics, cards := f.tables[tableRelics], f.tables[tableCards]
	for i := range relics.count() {
		if g.counterRelics[relics.at(i, relicID)] {
			return 0, false
		}
	}
	for i := range cards.count() {
		zone, id := cards.at(i, cardZone), cards.at(i, cardID)
		if (zone == hand && g.handDamage[id]) || ((zone == hand || zone == draw) && g.keepPlaying[id]) {
			return 0, false
		}
	}
	return end, true
}

type guardDecision struct {
	rows     []int
	event    string
	reason   string
	original int
	chosen   int
}

func (g *guardRules) mirrorBans(f observation, curses idSet) map[int]string {
	if g.mirrorPrompt < 0 || f.global(globalKind) != kindCardSelect || f.global(globalPromptKey) != g.mirrorPrompt {
		return nil
	}
	acts, cards := f.tables[tableActions], f.tables[tableCards]
	blocked := make(map[int]string)
	nonCurse := false
	for i := range f.actions {
		card := acts.at(i, actionSrcRow)
		if acts.at(i, actionVerb) != selectCard || !cards.contains(card) {
			continue
		}
		if curses[cards.at(card, cardID)] {
			blocked[i] = "curse_copy"
		} else {
			nonCurse = true
		}
	}
	if !nonCurse {
		return nil
	}
	return blocked
}

func (g *guardRules) fiddleBans(f observation) map[int]string {
	if g.chipPrompt < 0 || g.fiddle < 0 || f.global(globalKind) != kindCardSelect || f.global(globalPromptKey) != g.chipPrompt {
		return nil
	}
	relics, seat := f.tables[tableRelics], f.global(globalActingSeat)
	hasFiddle := false
	for i := range relics.count() {
		owner := relics.at(i, itemSeat)
		if relics.at(i, itemZone) != itemOwned || (owner >= 0 && seat >= 0 && owner != seat) {
			continue
		}
		id := relics.at(i, relicID)
		if g.discardRelics[id] {
			return nil
		}
		hasFiddle = hasFiddle || id == g.fiddle
	}
	if !hasFiddle {
		return nil
	}
	const sly = 1 << 5
	acts, cards := f.tables[tableActions], f.tables[tableCards]
	hasConfirm := false
	blocked := make(map[int]string)
	for i := range f.actions {
		switch acts.at(i, actionVerb) {
		case confirmSelected:
			hasConfirm = true
		case selectCard:
			card := acts.at(i, actionSrcRow)
			if cards.contains(card) && (g.discardCards[cards.at(card, cardID)] || cards.at(card, cardKeywords)&sly != 0) {
				return nil
			}
			blocked[i] = "fiddle_no_draw"
		}
	}
	if !hasConfirm {
		return nil
	}
	return blocked
}

func (g *guardRules) evaluate(f observation, raw *score, cycle []int, rules *menuRules, shop shopGuard,
	rewards *rewardState, preinfer rawPreinfer) guardDecision {
	acts, opts := f.tables[tableActions], f.tables[tableOptions]
	unsafe := make(map[int]string)
	if f.global(globalKind) == kindEvent {
		for i := range f.actions {
			row := acts.at(i, actionSrcRow)
			if acts.at(i, actionVerb) == chooseOption && opts.contains(row) &&
				opts.at(row, optionKind) == eventOption && opts.at(row, optionKey) == g.trial {
				unsafe[i] = "double_down"
			}
		}
	}
	reward := g.rewardBans(f, rules)
	reopen := rewards.reopen(f, rules, reward, g.mutatingRelics, preinfer)
	potions := g.potionBans(f, rules, shop)
	mirror := g.mirrorBans(f, rules.curses)
	fiddle := g.fiddleBans(f)
	effective := make(map[int]string)
	for _, group := range []map[int]string{unsafe, reward, reopen, potions, mirror, fiddle} {
		if len(group) == 0 {
			continue
		}
		combined := maps.Clone(effective)
		maps.Copy(combined, group)
		nLegal := 0
		for i := range f.actions {
			if combined[i] == "" && !slices.Contains(cycle, i) {
				nLegal++
			}
		}
		if nLegal > 0 {
			effective = combined
		}
	}
	best := func(blocked []int) int {
		for _, a := range raw.Actions {
			if !slices.Contains(cycle, a.Row) && !slices.Contains(blocked, a.Row) {
				return a.Row
			}
		}
		return 0
	}
	original := best(nil)
	d := guardDecision{original: original, chosen: original}
	if effective[original] != "" {
		d.rows = slices.Sorted(maps.Keys(effective))
		d.chosen = best(d.rows)
		switch {
		case unsafe[original] != "":
			d.event, d.reason = "trial_double_down", unsafe[original]
		case reward[original] != "":
			d.event, d.reason = "reward_relic_order", reward[original]
		case reopen[original] != "":
			d.event = "reward_reopen"
			if reopen[original] == "preinfer_skip" {
				d.reason = "preinfer_skip"
			}
		case potions[original] != "":
			d.event, d.reason = "pointless_potion_discard", potions[original]
		case mirror[original] != "":
			d.event, d.reason = "dollys_mirror_curse", mirror[original]
		case fiddle[original] != "":
			d.event, d.reason = "fiddle_gambling_chip", fiddle[original]
		}
	} else if len(unsafe) > 0 {
		kept := true
		for row := range unsafe {
			kept = kept && effective[row] != ""
		}
		if kept {
			d.rows = slices.Sorted(maps.Keys(unsafe))
		}
	}
	if f.global(globalKind) == kindCombat && (d.event == "" || d.event == "pointless_potion_discard") {
		verb := acts.at(d.chosen, actionVerb)
		if verb == 3 || verb == discardPotion {
			if row, ok := g.lethalPoison(f); ok && row != d.chosen &&
				!slices.Contains(cycle, row) && !slices.Contains(d.rows, row) {
				d.event, d.reason, d.chosen = "poison_lethal", "", row
			}
		}
	}
	return d
}
