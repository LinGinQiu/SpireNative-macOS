package main

import "errors"

const (
	kindMap = iota + 1
	kindCombat
	kindCardSelect
	kindReward
	kindCardReward
	kindEvent
	kindShop
	kindRest
	kindTreasure
	kindConfirm
	kindBundle
	kindCrystal
)

const (
	tableSeats   = 0
	tableCards   = 1
	tableRelics  = 6
	tablePotions = 7
	tableOptions = 12
	tableActions = 15
)

// Columns from the pinned SpireAdvisor OBS schema.
const (
	globalKind       = 0
	globalSubkind    = 1
	globalSeats      = 2
	globalActingSeat = 5
	globalMode       = 7
	globalInCombat   = 19
	globalPromptKey  = 24
	globalSelectMax  = 28
	globalSelected   = 29
	globalEvent      = 31
	globalEnchant    = 60

	seatCharacter = 1
	seatSlots     = 9
	cardZone      = 0
	cardID        = 4
	cardUpgrade   = 5
	cardKeywords  = 11
	cardEnchant   = 12
	itemSeat      = 0
	itemZone      = 1
	relicID       = 3

	optionKind     = 0
	optionSeat     = 1
	optionKey      = 3
	optionFlags    = 4
	optionRefTable = 7
	optionRefRow   = 8

	actionVerb     = 0
	actionSrcTable = 2
	actionSrcRow   = 3
)

const (
	deckUpgrade = 7
	deckEnchant = 9
	deckRemoval = 10
	zonePreview = 9

	itemOwned = 1
	itemOffer = 2

	eventOption  = 1
	restOption   = 2
	rewardOption = 3
	cardAlt      = 5

	blockedOption = (1 << 0) | (1 << 6)

	discardPotion   = 5
	selectCard      = 7
	confirmSelected = 8
	cancel          = 9
	chooseOption    = 11
	proceed         = 13
)

type roomKey struct {
	episode, act, floor, row, col, kind int32
}

type rowTable struct {
	data  []byte
	width int
}

func (t rowTable) count() int {
	return len(t.data) / (4 * t.width)
}

func (t rowTable) at(row, column int) int {
	return int(int32(u(t.data, 4*(row*t.width+column))))
}

func (t rowTable) contains(row int) bool {
	return row >= 0 && row < t.count()
}

type observation struct {
	data    []byte
	room    roomKey
	step    int32
	actions int
	tables  [16]rowTable
}

func (f observation) global(index int) int {
	return int(int32(u(f.data, 64+4*index)))
}

func (f observation) menu() bool {
	kind := f.global(globalKind)
	return f.global(globalInCombat) == 0 && kind != kindCombat && kind != kindCrystal
}

func (f observation) optionFor(action int, kind int) (int, bool) {
	a, options := f.tables[tableActions], f.tables[tableOptions]
	index := a.at(action, actionSrcRow)
	return index, a.at(action, actionVerb) == chooseOption && a.at(action, actionSrcTable) == tableOptions &&
		options.contains(index) && options.at(index, optionKind) == kind && options.at(index, optionFlags)&blockedOption == 0
}

func (f observation) ownedRelic(id int) bool {
	relics := f.tables[tableRelics]
	seat := f.global(globalActingSeat)
	for i := range relics.count() {
		if relics.at(i, itemZone) == itemOwned && relics.at(i, itemSeat) == seat && relics.at(i, relicID) == id {
			return true
		}
	}
	return false
}

func (f observation) offeredRelic(option int) (int, bool) {
	options, relics := f.tables[tableOptions], f.tables[tableRelics]
	row := options.at(option, optionRefRow)
	if options.at(option, optionRefTable) != tableRelics || !relics.contains(row) || relics.at(row, itemZone) != itemOffer {
		return 0, false
	}
	return relics.at(row, relicID), true
}

func (f observation) trailer(id, width int) rowTable {
	for pos := int(u(f.data, 632)) + len(f.tables[tableActions].data); pos+20 <= len(f.data); {
		count, columns := int(u(f.data, pos+4)), int(u(f.data, pos+8))
		if columns <= 0 || count > (len(f.data)-pos-20)/(4*columns) {
			break
		}
		end := pos + 20 + 4*count*columns
		if int(u(f.data, pos)) == id && columns == width {
			return rowTable{f.data[pos+20 : end], width}
		}
		pos = end
	}
	return rowTable{width: width}
}

func readObservation(b []byte) (observation, error) {
	invalid := errors.New("无法识别观测格式")
	if len(b) < 640 || len(b) > capBytes || len(b)%4 != 0 || string(b[:4]) != "SPOB" ||
		u(b, 4) != 1 || u(b, 8) != 1 || u(b, 12) != 0x82d83fd5 || u(b, 16) != 0x94be17d6 ||
		u(b, 28) != uint32(len(b)) || u(b, 32) < 20 || u(b, 32) > 27 || u(b, 36) != 64 {
		return observation{}, invalid
	}
	f := observation{data: b, step: int32(u(b, 24)), actions: int(u(b, 48))}
	if f.global(globalKind) < kindMap || f.global(globalKind) > kindCrystal || f.actions < 1 || f.actions > 2048 {
		return observation{}, invalid
	}
	if f.global(globalSeats) != 1 || f.global(globalMode) != 3 {
		return observation{}, errors.New("目前支持标准模式单人游戏")
	}
	widths := [...]int{32, 25, 8, 16, 10, 10, 9, 7, 5, 3, 6, 2, 14, 6, 6, 7}
	next := 640
	for id, width := range widths {
		entry := 320 + 20*id
		count := int(u(b, entry+4))
		if int(u(b, entry)) != id || int(u(b, entry+8)) != width || int(u(b, entry+12)) != next ||
			count > (len(b)-next)/(4*width) {
			return observation{}, invalid
		}
		end := next + 4*count*width
		f.tables[id] = rowTable{b[next:end], width}
		next = end
	}
	if f.tables[tableSeats].count() != 1 || f.tables[tableActions].count() != f.actions {
		return observation{}, invalid
	}
	f.room = roomKey{int32(u(b, 20)), int32(f.global(8)), int32(f.global(11)),
		int32(f.global(13)), int32(f.global(14)), int32(f.global(15))}
	return f, nil
}
