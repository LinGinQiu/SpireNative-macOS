"""Synthetic scene OBS for development comparisons with SpireAdvisor v1.9.0."""

import struct
from pathlib import Path

from spire.proto import fnv1a32, frame_problems, parse_frame
from spire.schema import (
    ActionCol, CardCol, CardSelectSub, CellCol, CreatureCol, EventFlag, G, H, ItemZone,
    Kind, MapNodeFlag, OptionCol, OptionFlag, OptionKind, RelicCol, RestFlag,
    SeatCol, SelFlag, Table, TreasurePhase, Verb, Zone,
)


def row(columns, **fields):
    values = [0] * len(columns)
    for name, value in fields.items():
        values[columns[name.upper()]] = value
    return values


def action(verb, table=-1, source=0):
    return row(ActionCol, verb=verb, src_table=table, src_row=source, tgt_row=-1)


def option(kind, key, pos, *, table=-1, target=-1, **fields):
    return row(
        OptionCol, kind=kind, key_id=key, pos=pos, ref_table=table, ref_row=target,
        var_off=-1, ref_off=-1, **fields,
    )


def pack_frame(seed, g, tables, step, *, n_tables=None):
    header = list(seed.header)
    header[H.STEP_ID] = step
    header[H.N_ACTIONS] = len(tables[Table.ACTIONS])
    prefix = bytearray(640)
    struct.pack_into("<64i", prefix, 64, *g)

    def add_table(table_id, count, width, data, inline=False):
        offset = len(prefix) + (20 if inline else 0)
        entry = struct.pack("<5I", table_id, count, width, offset, fnv1a32(data))
        if inline:
            prefix.extend(entry)
        else:
            at = 320 + 20 * table_id
            prefix[at:at + 20] = entry
        prefix.extend(data)

    for table in Table:
        width = seed.table(table).shape[1]
        rows = tables[table]
        data = b"".join(struct.pack(f"<{width}i", *r) for r in rows)
        add_table(int(table), len(rows), width, data)

    # Preserve the fixed-version extensions after the 16 base tables.
    source = seed.offsets[Table.ACTIONS] * 4 + seed.table(Table.ACTIONS).nbytes
    for table_id in range(16, header[H.N_TABLES]):
        stored_id, count, width, offset, _ = struct.unpack_from("<5I", seed.payload, source)
        assert stored_id == table_id and offset == source + 20
        source = offset + count * width * 4
        if n_tables is None or table_id < n_tables:
            add_table(table_id, count, width, seed.payload[offset:source], inline=True)
    assert source == len(seed.payload)

    header[H.FRAME_BYTES] = len(prefix)
    if n_tables is not None:
        assert 16 <= n_tables <= header[H.N_TABLES]
        header[H.N_TABLES] = n_tables
    struct.pack_into("<16i", prefix, 0, *header)
    encoded = bytes(prefix)
    problems = frame_problems(parse_frame(encoded, verify_hashes=True))
    assert not problems, problems
    return encoded


def menu_scenes(payload, vocab):
    seed = parse_frame(payload, verify_hashes=True)
    vid = vocab.id

    def menu(kind, step, actions, *, options=(), room="Event", floor=2, globals_=None, **tables_):
        g = list(seed.gvals)
        g[G.KIND] = kind
        g[G.KIND_SUB] = 0
        g[G.IN_COMBAT] = g[G.COMBAT_ROUND] = g[G.PLAYER_PHASE] = 0
        g[G.ACT_FLOOR] = g[G.TOTAL_FLOOR] = floor
        g[G.ROOM_TYPE] = vid("enum:RoomType", room)
        for k, v in (globals_ or {}).items():
            g[k] = v
        tables = {t: seed.table(t).tolist() for t in Table}
        tables[Table.CREATURES] = tables[Table.CREATURES][:1]
        seat = tables[Table.SEATS][0]
        seat[SeatCol.HAND_COUNT] = 0
        seat[SeatCol.HP] = 60
        seat[SeatCol.MAX_HP] = 80
        seat[SeatCol.ALIVE] = 1
        seat[SeatCol.DECK_COUNT] = 2
        seat[SeatCol.GOLD] = 99
        seat[SeatCol.POTION_SLOTS] = 2
        card = tables[Table.CARDS][0]
        deck = []
        for cid in ("DEFEND_IRONCLAD", "STRIKE_IRONCLAD"):
            copy = card.copy()
            copy[CardCol.CARD_ID] = vid("card", cid)
            copy[CardCol.ZONE], copy[CardCol.POS] = Zone.DECK, -1
            deck.append(copy)
        tables[Table.CARDS] = deck
        tables[Table.ACTIONS] = sorted(actions, key=lambda a: a[:6])
        tables[Table.OPTIONS] = options
        for k, v in tables_.items():
            tables[Table[k.upper()]] = v
        return pack_frame(seed, g, tables, step)

    def choose_many(n):
        return [action(Verb.CHOOSE_OPTION, Table.OPTIONS, i) for i in range(n)]

    def relic(name, zone=ItemZone.OFFER, pos=0):
        return row(RelicCol, zone=zone, pos=pos, relic_id=vid("relic", name), var_off=-1)

    neow_id = vid("event", "NEOW")
    event_relics = [relic(name, pos=i) for i, name in enumerate((
        "SMALL_CAPSULE", "NUTRITIOUS_OYSTER", "NEOWS_BONES",
    ))]
    yield "neow", menu(
        Kind.EVENT, 1, choose_many(3), floor=1, relics=event_relics,
        globals_={G.EVENT_ID: neow_id, G.ANCIENT_EVENT: neow_id, G.EVENT_FLAGS: EventFlag.ANCIENT},
        options=[option(OptionKind.EVENT_OPTION, 0, i, table=Table.RELICS, target=i) for i in range(3)],
    )

    def map_scene(height, width, step):
        pt = lambda name: vid("enum:MapPointType", name)
        st = lambda name: vid("enum:MapPointState", name)
        nodes = [[0, 0, pt("Ancient"), st("Traveled"), vid("enum:RoomType", "Event"), MapNodeFlag.START]]
        nodes.extend(
            [r, c, pt(("Monster", "Unknown", "Shop", "RestSite")[c % 4]),
             st("Travelable" if r == 1 else "Untravelable"), 0, 0]
            for r in range(1, height) for c in range(width)
        )
        edges = [[0, 1 + c] for c in range(width)] + [
            [1 + (r - 1) * width + c, 1 + r * width + c]
            for r in range(1, height - 1) for c in range(width)
        ]
        return menu(
            Kind.MAP, step, [action(Verb.TRAVEL, Table.MAP_NODES, c + 1) for c in range(width)],
            floor=1, room="Map", map_nodes=nodes, map_edges=edges, globals_={G.MAP_ROWS: height},
        )

    yield "map", map_scene(4, 3, 2)
    yield "large_map", map_scene(16, 6, 3)

    reward_key = lambda name: vid("enum:RewardType", name)
    yield "reward", menu(
        Kind.REWARD, 21, choose_many(3) + [action(Verb.PROCEED)], room="Monster",
        globals_={G.COMBATS_WON: 1}, relics=[relic("MOLTEN_EGG")],
        options=[
            option(OptionKind.REWARD_ITEM, reward_key("Gold"), 0, amount=13),
            option(OptionKind.REWARD_ITEM, reward_key("Card"), 1),
            option(OptionKind.REWARD_ITEM, reward_key("Relic"), 2, table=Table.RELICS, target=0),
        ],
    )

    card = seed.table(Table.CARDS)[0].tolist()
    offered = []
    for i, name in enumerate(("BASH", "DEFEND_IRONCLAD", "STRIKE_IRONCLAD")):
        offered_card = card.copy()
        offered_card[CardCol.ZONE], offered_card[CardCol.POS] = Zone.OFFER, i
        offered_card[CardCol.CARD_ID] = vid("card", name)
        offered.append(offered_card)
    yield "card_reward", menu(
        Kind.CARD_REWARD, 22, [action(Verb.PICK_OFFER_CARD, Table.CARDS, i) for i in range(3)] + choose_many(1),
        room="Monster", cards=offered,
        options=[option(OptionKind.CARD_REWARD_ALT, vid("card_reward_alt", "SKIP"), 0)],
    )

    yield "shop", menu(
        Kind.SHOP, 27, choose_many(2) + [action(Verb.PROCEED)], room="Shop", floor=4,
        relics=[relic("MOLTEN_EGG")], options=[
            option(OptionKind.SHOP_ENTRY, vid("shop_section", "CARD_REMOVAL"), 0, price=75,
                   flags=OptionFlag.STOCKED | OptionFlag.AFFORDABLE),
            option(OptionKind.SHOP_ENTRY, vid("shop_section", "RELIC"), 1, price=80, table=Table.RELICS, target=0,
                   flags=OptionFlag.STOCKED | OptionFlag.AFFORDABLE),
        ],
    )
    yield "rest", menu(
        Kind.REST, 30, choose_many(2), room="RestSite", floor=5,
        globals_={G.REST_FLAGS: RestFlag.HAS_OPTIONS}, options=[
            option(OptionKind.REST_OPTION, vid("rest_option", "HEAL"), 0, amount=24),
            option(OptionKind.REST_OPTION, vid("rest_option", "SMITH"), 1),
        ],
    )

    choices = []
    for i, c in enumerate(offered[:2]):
        choice = c.copy()
        choice[CardCol.ZONE], choice[CardCol.POS] = Zone.CHOICE, i
        choices.append(choice)
    for name, sub, step, room, floor in (
        ("upgrade", CardSelectSub.DECK_UPGRADE, 31, "RestSite", 5),
        ("removal", CardSelectSub.DECK_REMOVAL, 28, "Shop", 4),
    ):
        yield name, menu(
            Kind.CARD_SELECT, step,
            [action(Verb.SELECT_CARD, Table.CARDS, i) for i in range(2)] + [action(Verb.CANCEL)],
            room=room, floor=floor, cards=choices,
            globals_={G.KIND_SUB: sub, G.SEL_FLAGS: SelFlag.CANCELABLE, G.SEL_MIN: 1, G.SEL_MAX: 1},
        )

    choose_cards = [action(Verb.SELECT_CARD, Table.CARDS, i) for i in range(2)]
    cursed = choices[0].copy()
    cursed[CardCol.CARD_ID] = vid("card", "REGRET")
    mirror_prompt = vid("prompt_key", "relics/DOLLYS_MIRROR.selectionScreenPrompt")
    for name, cards in (("mirror_mixed", [cursed, choices[1]]), ("mirror_curse_only", [cursed, cursed])):
        yield name, menu(
            Kind.CARD_SELECT, 37, choose_cards, cards=cards,
            globals_={G.KIND_SUB: CardSelectSub.DECK_GENERIC, G.SEL_MIN: 1, G.SEL_MAX: 1, G.PROMPT_KEY: mirror_prompt},
        )

    chip_prompt = vid("prompt_key", "relics/GAMBLING_CHIP.selectionScreenPrompt")
    sly = choices[0].copy()
    sly[CardCol.KEYWORD_BITS] |= 1 << 5
    for name, cards in (("fiddle_chip", choices), ("fiddle_chip_sly", [sly, choices[1]])):
        yield name, menu(
            Kind.CARD_SELECT, 38, choose_cards + [action(Verb.CONFIRM_SELECTION)], room="Monster", cards=cards,
            relics=[relic("FIDDLE", zone=ItemZone.OWNED), relic("GAMBLING_CHIP", zone=ItemZone.OWNED, pos=1)],
            globals_={G.KIND_SUB: CardSelectSub.HAND_DISCARD, G.SEL_MAX: 2, G.PROMPT_KEY: chip_prompt},
        )

    yield "treasure", menu(
        Kind.TREASURE, 33, [action(Verb.OPEN_CHEST)], room="Treasure", floor=6,
        globals_={G.TREASURE_PHASE: TreasurePhase.CHEST, G.KIND_SUB: TreasurePhase.CHEST},
    )
    yield "confirm", menu(
        Kind.CONFIRM, 34, choose_many(2), floor=7,
        options=[option(OptionKind.CONFIRM_CHOICE, 0, i) for i in range(2)],
    )
    yield "bundle", menu(
        Kind.BUNDLE, 35, choose_many(2), floor=7,
        options=[option(OptionKind.BUNDLE, 0, i) for i in range(2)],
    )
    yield "crystal", menu(
        Kind.CRYSTAL, 36, [action(Verb.CRYSTAL_CLICK, Table.CELLS, i) for i in range(2)], floor=7,
        cells=[row(CellCol, x=i, hidden=1) for i in range(2)],
    )


def ux_scenes(payload, vocab):
    neow = next(frame for name, frame in menu_scenes(payload, vocab) if name == "neow")
    event = parse_frame(neow, verify_hashes=True)
    globals_ = list(event.gvals)
    globals_[G.EVENT_ID] = vocab.id("event", "TRIAL")
    globals_[G.ANCIENT_EVENT] = globals_[G.EVENT_FLAGS] = 0
    tables = {t: event.table(t).tolist() for t in Table}
    tables[Table.OPTIONS][0][OptionCol.KEY_ID] = vocab.id("event_option_key", "TRIAL.pages.REJECT.options.DOUBLE_DOWN")
    yield "trial", pack_frame(event, globals_, tables, 1)

    fight = parse_frame(payload, verify_hashes=True)
    tables = {t: fight.table(t).tolist() for t in Table}
    enemy = next(c for c in tables[Table.CREATURES] if c[CreatureCol.SEAT] < 0)
    enemy[CreatureCol.POISON_NEXT_TURN] = enemy[CreatureCol.HP]
    yield "poison", pack_frame(fight, list(fight.gvals), tables, 10)


def skipped_reward_sequence(scenes, relic_id=None):
    reward = parse_frame(scenes["reward"], verify_hashes=True)
    offer = parse_frame(scenes["card_reward"], verify_hashes=True)
    reward_tables = {t: reward.table(t).tolist() for t in Table}
    reward_tables[Table.OPTIONS] = reward_tables[Table.OPTIONS][1:]
    if relic_id is None:
        reward_tables[Table.RELICS] = []
        reward_tables[Table.OPTIONS] = reward_tables[Table.OPTIONS][:1]
    else:
        reward_tables[Table.RELICS][0][RelicCol.RELIC_ID] = relic_id
    reward_tables[Table.ACTIONS] = [
        action(Verb.CHOOSE_OPTION, Table.OPTIONS, i) for i in range(len(reward_tables[Table.OPTIONS]))
    ] + [action(Verb.PROCEED)]
    opened = pack_frame(reward, list(reward.gvals), reward_tables, 21)

    offer_tables = {t: offer.table(t).tolist() for t in Table}
    deck = reward_tables[Table.CARDS]
    offer_tables[Table.CARDS] = deck + offer_tables[Table.CARDS]
    for a in offer_tables[Table.ACTIONS]:
        if a[ActionCol.SRC_TABLE] == Table.CARDS:
            a[ActionCol.SRC_ROW] += len(deck)
    choices = pack_frame(offer, list(offer.gvals), offer_tables, 22)

    # Public HP changes the tokenized screen without changing the offered pack
    # or the deck/relic state used by the reward reopening guard.
    reward_tables[Table.SEATS][0][SeatCol.HP] += 1
    reward_tables[Table.CREATURES][0][CreatureCol.HP] += 1
    returned = pack_frame(reward, list(reward.gvals), reward_tables, 23)
    if relic_id is None:
        return opened, choices, returned
    reward_tables[Table.OPTIONS].pop()
    reward_tables[Table.ACTIONS].pop(1)
    reward_tables[Table.RELICS][0][RelicCol.ZONE] = ItemZone.OWNED
    return opened, choices, returned, pack_frame(reward, list(reward.gvals), reward_tables, 24)


if __name__ == "__main__":
    import argparse
    from spire.vocab import Vocab

    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("seed", type=Path)
    parser.add_argument("vocab", type=Path)
    parser.add_argument("out", type=Path)
    args = parser.parse_args()
    args.out.mkdir()
    for name, frame in menu_scenes(args.seed.read_bytes(), Vocab.load(args.vocab)):
        (args.out / f"{name}.obs").write_bytes(frame)
