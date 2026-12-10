"""Replay synthetic Ironclad decisions against the native and upstream CPU servers."""

import argparse
import contextlib
import math
import os
import struct
import subprocess
import sys
from pathlib import Path


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    for name in ("pilot", "raw", "graph", "fixture", "upstream", "checkpoint"):
        parser.add_argument(name, type=Path)
    parser.add_argument("--menus", action="store_true", help="exercise the rule-enabled expanded graph")
    parser.add_argument("--ux", action="store_true", help="exercise the migrated UXGuard rules")
    args = parser.parse_args()
    if args.ux and not args.menus:
        parser.error("--ux requires --menus")
    sys.path.insert(0, str(args.upstream / "server"))

    import torch
    from infer import AdvisorEngine
    from protocol import AdvisorClient
    from scene_fixtures import menu_scenes, skipped_reward_sequence, ux_scenes
    from spire.proto import fnv1a32, frame_problems, parse_frame
    from spire.schema import CreatureCol, G, H, Kind, Table

    def set_word(payload, index, value):
        struct.pack_into("<i", payload, 4 * index, int(value))

    def validate(payload):
        problems = frame_problems(parse_frame(payload, verify_hashes=True))
        assert not problems, problems
        return bytes(payload)

    def combat(payload, step, *, damage=0, round_number=1, floor=2, auto_steps=0):
        edited = bytearray(payload)
        set_word(edited, H.STEP_ID, step)
        set_word(edited, H.AUTO_STEPS, auto_steps)
        set_word(edited, 16 + G.COMBAT_ROUND, round_number)
        set_word(edited, 16 + G.TOTAL_FLOOR, floor)
        if damage:
            directory = 320 + int(Table.CREATURES) * 20
            _, count, width, offset, _ = struct.unpack_from("<IIIII", edited, directory)
            for row in range(count):
                start = offset + row * width * 4
                seat = struct.unpack_from("<i", edited, start + CreatureCol.SEAT * 4)[0]
                current_hp = struct.unpack_from("<i", edited, start + CreatureCol.HP * 4)[0]
                if seat < 0 and current_hp > damage:
                    for field in (CreatureCol.HP, CreatureCol.HP_DISPLAY):
                        position = start + field * 4
                        hp = struct.unpack_from("<i", edited, position)[0]
                        if hp > damage:
                            struct.pack_into("<i", edited, position, hp - damage)
                    break
            else:
                raise AssertionError("fixture lacks an enemy")
            digest = fnv1a32(memoryview(edited)[offset:offset + count * width * 4])
            struct.pack_into("<I", edited, directory + 16, digest)
        return validate(edited)

    def singleton(payload):
        edited = bytearray(payload)
        directory = 320 + int(Table.ACTIONS) * 20
        _, count, width, offset, _ = struct.unpack_from("<IIIII", edited, directory)
        assert count > 1
        end = offset + width * 4
        del edited[end:offset + count * width * 4]
        set_word(edited, H.FRAME_BYTES, len(edited))
        set_word(edited, H.N_ACTIONS, 1)
        struct.pack_into("<I", edited, directory + 4, 1)
        struct.pack_into("<I", edited, directory + 16, fnv1a32(memoryview(edited)[offset:end]))
        for table in range(16, 27):
            _, rows, cols, _, _ = struct.unpack_from("<IIIII", edited, end)
            struct.pack_into("<I", edited, end + 12, end + 20)
            assert struct.unpack_from("<I", edited, end)[0] == table
            end += 20 + rows * cols * 4
        assert end == len(edited)
        return validate(edited)

    @contextlib.contextmanager
    def server():
        argv = [args.pilot, args.raw, args.graph, "0"]
        if args.menus:
            argv.append(args.upstream / "vocab")
        with subprocess.Popen(
            argv,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            text=True,
            env={**os.environ, "SPIRENATIVE_UX_GUARD": "1" if args.ux else "0"},
        ) as process:
            try:
                line = process.stdout.readline()
                assert "127.0.0.1:" in line, line or process.stderr.read()
                yield int(line.split("127.0.0.1:", 1)[1].split("。", 1)[0])
            finally:
                process.terminate()
                process.communicate(timeout=5)

    torch.set_num_threads(1)
    torch.set_num_interop_threads(1)
    upstream = AdvisorEngine(
        args.checkpoint, device="cpu", vocab_dir=args.upstream / "vocab", ux_guard=args.ux
    )
    assert upstream.model.reset_flags == 16775963
    assert not upstream.model.tok.config.public_history, "fixture targets the pinned Ironclad model"
    seed = validate(args.fixture.read_bytes())
    first = combat(seed, 10)
    after_card = combat(seed, 11, damage=1)
    next_turn = combat(seed, 12, damage=2, round_number=2, auto_steps=1)
    next_room = combat(seed, 16, floor=3)
    flags = 16775963
    max_error = 0.0

    def compare(actual, expected):
        nonlocal max_error
        assert actual["ok"] and expected["ok"], (actual, expected)
        assert actual["n_actions"] == expected["n_actions"]
        assert [a["row"] for a in actual["actions"]] == [a["row"] for a in expected["actions"]]
        for a, e in zip(actual["actions"], expected["actions"]):
            assert a["banned"] == e["banned"]
            for key in ("logit", "prob"):
                max_error = max(max_error, abs(a[key] - e[key]))
        for key in ("value", "pwin", "floors_pred", "hp_pred", "entropy", "entropy_norm"):
            if expected[key] is None:
                assert actual[key] is None, key
            else:
                max_error = max(max_error, abs(actual[key] - expected[key]))
        for key in ("cycle_banned", "removal_rule", "rule_row", "banned_rows",
                    "ux_guard_banned_rows", "ux_guard_event", "ux_guard_reason"):
            assert actual["status"][key] == expected["status"][key], (key, actual["status"], expected["status"])
        assert max_error < 2e-4, max_error

    with server() as port, AdvisorClient(port=port, timeout=10) as client:
        hello = client.call({"op": "hello", "client": "SpireAdvisor/1.8.0"})
        assert hello["model"]["tokenizer"]["reset_flags"] == flags

        def request(payload, req_id, *, row=-1, previous=None, game="sequence", peek=False):
            return client.infer(
                req_id, game, payload, prev_action=row, prev_step_id=previous,
                reset_flags=flags, game_mode="STANDARD", peek=peek,
            )

        def reference(payload, req_id, *, row=-1, previous=None, game="sequence", peek=False):
            return upstream.infer(
                req_id=req_id, game=game, frame_bytes=payload, prev_action=row,
                prev_step_id=previous, reset_flags=flags, game_mode="STANDARD", peek=peek,
            )

        if not args.menus:
            for kind in (Kind.EVENT, Kind.MAP):
                outside = bytearray(first)
                set_word(outside, 16 + G.KIND, kind)
                set_word(outside, 16 + G.IN_COMBAT, 0)
                rejected = request(outside, 1)
                assert not rejected["ok"] and "战斗外场景" in rejected["error"], rejected

        a = request(first, 2)
        compare(a, reference(first, 2))
        retry = bytearray(first)
        set_word(retry, H.HOST_US, 23)
        assert request(retry, 3)["actions"] == a["actions"]

        b = request(after_card, 4, row=0, previous=10)
        compare(b, reference(after_card, 4, row=0, previous=10))
        assert {row["row"]: row["logit"] for row in a["actions"]} != {
            row["row"]: row["logit"] for row in b["actions"]
        }, "changed observation returned the opening scores"
        assert not request(first, 6)["ok"], "stale request rewound state"
        corrupt = next_turn[:-1] + bytes([next_turn[-1] ^ 1])
        assert not request(corrupt, 7, row=1, previous=11)["ok"]
        compare(
            request(next_turn, 8, row=1, previous=11),
            reference(next_turn, 8, row=1, previous=11),
        )
        compare(
            request(next_room, 9, row=0, previous=12),
            reference(next_room, 9, row=0, previous=12),
        )
        assert not request(next_turn, 10)["ok"], "stale request rewound the room"

        assert client.reset("sequence")["ok"]
        compare(
            request(after_card, 10),
            reference(after_card, 10, game="reset-comparison"),
        )
        single = singleton(first)
        only = request(single, 11, game="singleton")
        compare(only, reference(single, 11, game="singleton"))
        assert only["n_actions"] == 1 and math.isfinite(only["entropy_norm"])
        changed = combat(seed, 10, damage=3)
        compare(
            request(changed, 12, game="singleton"),
            reference(changed, 12, game="updated-same-step"),
        )
        if args.menus:
            scenes = dict(menu_scenes(seed, upstream.model.vocab))
            for i, (name, payload) in enumerate(scenes.items(), 20):
                compare(request(payload, i, game=name), reference(payload, i, game=name))

            sequence = [scenes["neow"], scenes["large_map"], first, next_turn,
                        scenes["reward"], scenes["card_reward"], scenes["shop"], scenes["removal"],
                        scenes["rest"], scenes["upgrade"], scenes["treasure"]]
            previous, row = None, -1
            for i, payload in enumerate(sequence, 50):
                replayed = request(payload, i, game="whole-path", row=row, previous=previous)
                compare(replayed, reference(payload, i, game="whole-path", row=row, previous=previous))
                row = replayed["actions"][0]["row"]
                previous = parse_frame(payload).step_id

            neow = scenes["neow"]
            compare(request(neow, 80, game="loop"), reference(neow, 80, game="loop"))
            repeated = bytearray(neow)
            set_word(repeated, H.STEP_ID, 2)
            compare(
                request(bytes(repeated), 81, game="loop", row=0, previous=1, peek=True),
                reference(bytes(repeated), 81, game="loop", row=0, previous=1, peek=True),
            )
            assert request(neow, 82, game="interleaved")["status"]["banned_rows"] == []
            looped = request(bytes(repeated), 83, game="loop", row=0, previous=1)
            compare(looped, reference(bytes(repeated), 83, game="loop", row=0, previous=1))
            assert looped["status"]["banned_rows"] == [0]
            assert request(bytes(repeated), 84, game="loop", row=0, previous=1)["actions"] == looped["actions"]
            set_word(repeated, H.STEP_ID, 3)
            last = request(bytes(repeated), 85, game="loop", row=1, previous=2)
            compare(last, reference(bytes(repeated), 85, game="loop", row=1, previous=2))
            assert last["status"]["banned_rows"] == [0, 1] and last["entropy_norm"] == 0
            assert client.reset("loop")["ok"]
            assert request(neow, 86, game="loop")["status"]["banned_rows"] == []
        if args.ux:
            for i, (name, payload) in enumerate(ux_scenes(seed, upstream.model.vocab), 90):
                actual, expected = request(payload, i, game=name), reference(payload, i, game=name)
                compare(actual, expected)
                if name == "trial":
                    assert actual["status"]["ux_guard_banned_rows"] == [0]
                if name == "poison":
                    assert actual["ux_guard_event"] == "poison_lethal", actual
            previous = None
            for i, payload in enumerate(skipped_reward_sequence(scenes), 95):
                params = dict(game="skip-sequence", row=0 if previous is not None else -1, previous=previous)
                actual, expected = request(payload, i, **params), reference(payload, i, **params)
                compare(actual, expected)
                previous = parse_frame(payload).step_id
            assert actual["ux_guard_event"] == "reward_reopen", actual
            start = upstream.ux_guard.stats.reward_preinfer_calls
            previous = None
            relic = upstream.model.vocab.id("relic", "BURNING_BLOOD")
            for i, payload in enumerate(skipped_reward_sequence(scenes, relic), 101):
                row = 1 if previous == 23 else 0 if previous is not None else -1
                params = dict(game="reward-preinfer", row=row, previous=previous)
                actual, expected = request(payload, i, **params), reference(payload, i, **params)
                compare(actual, expected)
                previous = parse_frame(payload).step_id
            assert upstream.ux_guard.stats.reward_preinfer_calls == start + 1
    print(f"PASS: continuous decisions, room/reset boundaries, single action; max absolute error {max_error:.3g}")
    if args.menus:
        print(f"PASS: {len(scenes)} menu fixtures, cross-scene replay, cycle masks, peek and game isolation")
    if args.ux:
        print("PASS: Trial.DoubleDown mask, guaranteed poison lethal, reward reopening and relic-change pre-inference")


if __name__ == "__main__":
    main()
