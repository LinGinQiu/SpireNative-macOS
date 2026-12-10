// Rebuild public card-reward observations as in SpireAdvisor v1.8.0 (MIT, YuuLuo).
package main

import (
	"cmp"
	"encoding/binary"
	"hash/fnv"
	"slices"
)

type obsRows [][]int

func copyRows(table rowTable) obsRows {
	rows := make(obsRows, table.count())
	for i := range rows {
		rows[i] = make([]int, table.width)
		for j := range rows[i] {
			rows[i][j] = table.at(i, j)
		}
	}
	return rows
}

func rowOrder(left, right []int, cols ...int) int {
	for _, c := range cols {
		if order := cmp.Compare(left[c], right[c]); order != 0 {
			return order
		}
	}
	return 0
}

type tableIndices map[int]map[int]int

// retainRows appends retained rows and maps the source indices to the merged table.
func retainRows(result obsRows, source rowTable, column int, retain func(int) bool) (obsRows, map[int]int) {
	index := make(map[int]int)
	for i, row := range copyRows(source) {
		if retain(row[column]) {
			index[i] = len(result)
			result = append(result, row)
		}
	}
	return result, index
}

func findRowByKeys(old rowTable, row int, current obsRows, cols ...int) (int, bool) {
	if !old.contains(row) {
		return 0, false
	}
	for i, candidate := range current {
		match := true
		for _, col := range cols {
			match = match && old.at(row, col) == candidate[col]
		}
		if match {
			return i, true
		}
	}
	return 0, false
}

func bindOwnerRows(source rowTable, indices tableIndices, keepA, keepB int) obsRows {
	var rows obsRows
	for _, row := range copyRows(source) {
		if mapped, ok := indices[row[0]][row[1]]; ok {
			row[1] = mapped
			rows = append(rows, row)
		} else if row[0] == keepA || row[0] == keepB {
			rows = append(rows, row)
		}
	}
	return rows
}

// rewardObservation only uses currently public state and the earlier visible offer.
func rewardObservation(live, offer observation, rules *menuRules) []byte {
	const tableVars, tablePowers, tableRefs, tableCells = 2, 4, 13, 14
	const offerZone, cardLink = 8, 22
	owned := func(zone int) bool { return zone == itemOwned }
	var tables [27]obsRows
	for i := range live.tables {
		tables[i] = copyRows(live.tables[i])
	}
	liveMap, offerMap := make(tableIndices), make(tableIndices)
	tables[tableCards], liveMap[tableCards] = retainRows(nil, live.tables[tableCards], cardZone, func(zone int) bool { return zone != offerZone })
	tables[tableCards], offerMap[tableCards] = retainRows(tables[tableCards], offer.tables[tableCards], cardZone, func(zone int) bool { return zone == offerZone })
	tables[tableRelics], liveMap[tableRelics] = retainRows(nil, live.tables[tableRelics], itemZone, owned)
	tables[tablePotions], liveMap[tablePotions] = retainRows(nil, live.tables[tablePotions], itemZone, owned)
	for _, indices := range []tableIndices{liveMap, offerMap} {
		for _, row := range indices[tableCards] {
			link := tables[tableCards][row][cardLink]
			if link >= 0 {
				mapped, ok := indices[tableCards][link]
				if !ok {
					mapped = -1
				}
				tables[tableCards][row][cardLink] = mapped
			}
		}
	}

	relink := func(row []int, tableCol, rowCol int) {
		table, old := row[tableCol], row[rowCol]
		if table < 0 || old < 0 {
			return
		}
		var mapped int
		var found bool
		switch table {
		case tableCards:
			mapped, found = offerMap[tableCards][old]
		case tableRelics:
			mapped, found = findRowByKeys(offer.tables[tableRelics], old, tables[tableRelics], itemSeat, relicID)
		case tablePotions:
			mapped, found = findRowByKeys(offer.tables[tablePotions], old, tables[tablePotions], itemSeat, 2)
		default:
			return
		}
		if found {
			row[rowCol] = mapped
		} else {
			row[tableCol], row[rowCol] = -1, -1
		}
	}
	for _, table := range []int{tableOptions, tableRefs, tableCells} {
		tables[table] = copyRows(offer.tables[table])
	}
	for _, row := range tables[tableOptions] {
		relink(row, optionRefTable, optionRefRow)
	}
	for _, row := range tables[tableRefs] {
		relink(row, 4, 5)
	}
	vars := append(bindOwnerRows(live.tables[tableVars], liveMap, tablePowers, -1),
		bindOwnerRows(offer.tables[tableVars], offerMap, tableOptions, -1)...)
	slices.SortStableFunc(vars, func(a, b []int) int { return rowOrder(a, b, 0, 1, 2, 3) })
	tables[tableVars] = vars
	for table, offset := range map[int]int{tableCards: 20, tablePowers: 7, tableRelics: 7, tablePotions: 5, tableOptions: 10} {
		for _, row := range tables[table] {
			row[offset], row[offset+1] = -1, 0
		}
		for i, v := range vars {
			if v[0] != table || v[1] < 0 || v[1] >= len(tables[table]) {
				continue
			}
			owner := tables[table][v[1]]
			if owner[offset] < 0 {
				owner[offset] = i
			}
			owner[offset+1]++
		}
	}

	var actions obsRows
	hasPotionActions := false
	for _, row := range copyRows(offer.tables[tableActions]) {
		switch row[actionSrcTable] {
		case tableCards:
			mapped, ok := offerMap[tableCards][row[actionSrcRow]]
			if !ok {
				continue
			}
			row[actionSrcRow] = mapped
		case tablePotions:
			hasPotionActions = true
			continue
		}
		actions = append(actions, row)
	}
	if hasPotionActions {
		for _, row := range copyRows(live.tables[tableActions]) {
			if mapped, ok := liveMap[tablePotions][row[actionSrcRow]]; ok &&
				row[actionVerb] == discardPotion && row[actionSrcTable] == tablePotions {
				row[actionSrcRow] = mapped
				actions = append(actions, row)
			}
		}
	}
	if len(actions) == 0 {
		return nil
	}
	slices.SortStableFunc(actions, func(a, b []int) int { return slices.Compare(a[:6], b[:6]) })
	tables[tableActions] = actions

	extensionCols := [...]int{17, 11, 5, 12, 7, 12, 13, 5, 6, 7, 8}
	for i, width := range extensionCols {
		id := 16 + i
		tables[id] = copyRows(live.trailer(id, width))
	}
	tables[20] = append(bindOwnerRows(live.trailer(20, 7), liveMap, tablePowers, -1),
		bindOwnerRows(offer.trailer(20, 7), offerMap, tableOptions, -1)...)
	slices.SortStableFunc(tables[20], func(a, b []int) int { return slices.Compare(a[:6], b[:6]) })
	tables[22] = bindOwnerRows(live.trailer(22, 13), tableIndices{tableRelics: liveMap[tableRelics]}, tablePowers, -1)
	slices.SortStableFunc(tables[22], func(a, b []int) int { return slices.Compare(a[:12], b[:12]) })
	tables[24] = nil
	for _, source := range []struct {
		frame observation
		index map[int]int
	}{{live, liveMap[tableCards]}, {offer, offerMap[tableCards]}} {
		for _, row := range copyRows(source.frame.trailer(24, 6)) {
			if mapped, ok := source.index[row[0]]; ok {
				row[0] = mapped
				tables[24] = append(tables[24], row)
			}
		}
	}
	slices.SortStableFunc(tables[24], func(a, b []int) int { return rowOrder(a, b, 0, 2, 3) })
	tables[26] = parentRewardMenu(live, offer, rules)

	buf := append([]byte(nil), live.data[:640]...)
	word := func(at, value int) { binary.LittleEndian.PutUint32(buf[4*at:], uint32(value)) }
	word(6, int(live.step)+1)
	word(10, int(u(live.data, 40))&^4)
	word(12, len(actions))
	word(13, 0)
	word(16+globalKind, kindCardReward)
	word(16+globalSubkind, offer.global(globalSubkind))
	word(16+35, 0)
	word(16+38, offer.global(38))
	for i, rows := range tables[:int(u(live.data, 32))] {
		dir := 320 + i*20
		var width int
		if i < 16 {
			width = live.tables[i].width
		} else {
			dir = len(buf)
			buf = append(buf, make([]byte, 20)...)
			width = extensionCols[i-16]
		}
		offset := len(buf)
		for _, row := range rows {
			for _, field := range row {
				buf = binary.LittleEndian.AppendUint32(buf, uint32(field))
			}
		}
		checksum := fnv.New32a()
		_, _ = checksum.Write(buf[offset:])
		for j, field := range []int{i, len(rows), width, offset, int(checksum.Sum32())} {
			word(dir/4+j, field)
		}
	}
	word(7, len(buf))
	return buf
}

func parentRewardMenu(live, offer observation, rules *menuRules) obsRows {
	const affordable, enabled, pending = 1, 4, 8
	seat := max(0, live.global(globalActingSeat))
	player, opts, refs := live.tables[tableSeats], live.tables[tableOptions], live.tables[13]
	gold, slots := player.at(0, 8), player.at(0, seatSlots)
	freeSlot := len(live.potionSlots()) < slots
	var rows obsRows
	for _, row := range copyRows(offer.trailer(26, 8)) {
		switch row[0] {
		case kindReward:
			continue
		case kindShop:
			if row[4] >= 0 {
				row[6] &^= affordable
				if gold >= row[4] {
					row[6] |= affordable
				}
			}
			if row[1] == 7 && slots > 0 {
				row[6] &^= enabled
				if freeSlot {
					row[6] |= enabled
				}
			}
		}
		rows = append(rows, row)
	}
	referenced := func(at, table, category int) int {
		items := live.tables[table]
		index := opts.at(at, optionRefRow)
		if opts.at(at, optionRefTable) == table && items.contains(index) {
			return items.at(index, 3)
		}
		offset, size := opts.at(at, 12), opts.at(at, 13)
		if offset >= 0 && size > 0 {
			for j := offset; j < min(offset+size, refs.count()); j++ {
				if refs.at(j, 2) == category {
					return refs.at(j, 3)
				}
			}
		}
		return 0
	}
	for i := range opts.count() {
		if opts.at(i, optionKind) != rewardOption || opts.at(i, optionSeat) != seat {
			continue
		}
		pos := max(0, min(63, opts.at(i, 2)))
		switch key := opts.at(i, optionKey); {
		case key == rules.relic:
			if id := referenced(i, tableRelics, 2); id > 0 {
				rows = append(rows, []int{kindReward, 1, 2, id, -1, -1, pending | enabled, pos})
			}
		case key == rules.potion:
			mark := pending
			if opts.at(i, optionFlags)&1 == 0 {
				mark |= enabled
			}
			if id := referenced(i, tablePotions, 3); id > 0 {
				rows = append(rows, []int{kindReward, 3, 3, id, -1, -1, mark, pos})
			}
		case key == rules.gold:
			rows = append(rows, []int{kindReward, 4, 0, 0, -1, max(0, opts.at(i, 6)), pending | enabled, pos})
		case rules.cardPacks[key]:
			rows = append(rows, []int{kindReward, 2, 0, 0, -1, -1, pending | enabled, pos})
		}
	}
	order := func(a, b []int) int { return rowOrder(a, b, 0, 1, 7, 2, 3, 4, 5) }
	slices.SortStableFunc(rows, order)
	rows = slices.CompactFunc(rows, func(a, b []int) bool { return order(a, b) == 0 })
	return rows[:min(len(rows), 64)]
}
