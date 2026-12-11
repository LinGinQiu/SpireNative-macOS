"""Compare the six native Standard solo profiles with the pinned Python server."""

import argparse
import json
import subprocess
import sys
import time
from pathlib import Path


def scenarios(seed, vocab, character, tables):
    from scene_fixtures import action, menu_scenes, pack_frame, row, skipped_reward_sequence
    from spire.proto import parse_frame
    from spire.schema import (
        ActionCol, ArrowCol, CardCol, ItemZone, OrbCol, PotionCol, SeatCol, Table, Verb,
    )

    starters = {vocab.id("card", f"{card}_IRONCLAD"): vocab.id("card", f"{card}_{character}")
                for card in ("STRIKE", "DEFEND")}
    generated = {"combat": seed, **dict(menu_scenes(seed, vocab))}
    for name, payload in generated.items():
        frame = parse_frame(payload, verify_hashes=True)
        entities = {table: frame.table(table).tolist() for table in Table}
        entities[Table.SEATS][0][SeatCol.CHARACTER_ID] = vocab.id("character", character)
        for card in entities[Table.CARDS]:
            original = card[CardCol.CARD_ID]
            card[CardCol.CARD_ID] = starters.get(original, original)
        yield name, pack_frame(frame, list(frame.gvals), entities, frame.step_id, n_tables=tables)
        if name != "combat":
            continue

        seat = entities[Table.SEATS][0]
        if character == "DEFECT":
            seat[SeatCol.ORB_CAPACITY] = 3
            entities[Table.ORBS] = [row(OrbCol, orb_id=vocab.id("orb", "LIGHTNING_ORB"), passive=3, evoke=8)]
        elif character == "REGENT":
            seat[SeatCol.STARS] = 4
        elif character == "FOOL":
            seat[SeatCol.ARROW_SLOTS] = 3
            seat[SeatCol.ARROWS_AVAILABLE] = 1
            seat[SeatCol.MELODY_BITS] = 1
            entities[Table.ARROWS] = [row(ArrowCol, status=1)]
        seat[SeatCol.POTION_SLOTS] = 2
        entities[Table.POTIONS] = [
            row(PotionCol, zone=ItemZone.OWNED, potion_id=vocab.id("potion", "FIRE_POTION"), var_off=-1)
        ]
        entities[Table.ACTIONS].append(action(Verb.DISCARD_POTION, Table.POTIONS))
        entities[Table.ACTIONS].sort(key=lambda a: tuple(a[c] for c in list(ActionCol)[:6]))
        yield "combat_potion", pack_frame(frame, list(frame.gvals), entities, frame.step_id, n_tables=tables)
    scenes = dict(generated)
    for index, payload in enumerate(skipped_reward_sequence(scenes, vocab.id("relic", "BURNING_BLOOD"))):
        frame = parse_frame(payload, verify_hashes=True)
        entities = {table: frame.table(table).tolist() for table in Table}
        entities[Table.SEATS][0][SeatCol.CHARACTER_ID] = vocab.id("character", character)
        for card in entities[Table.CARDS]:
            original = card[CardCol.CARD_ID]
            card[CardCol.CARD_ID] = starters.get(original, original)
        yield f"reward_step_{index}", pack_frame(
            frame, list(frame.gvals), entities, frame.step_id, n_tables=tables
        )


def compare(native, original):
    assert native["ok"] and original["ok"], (native, original)
    assert [a["row"] for a in native["actions"]] == [a["row"] for a in original["actions"]]
    error = 0.0
    for got, expected in zip(native["actions"], original["actions"]):
        assert got["banned"] == expected["banned"], (got, expected)
        error = max(error, abs(got["logit"] - expected["logit"]), abs(got["prob"] - expected["prob"]))
    for key in ("value", "pwin", "floors_pred", "hp_pred"):
        if original[key] is None:
            assert native[key] is None, key
        else:
            error = max(error, abs(native[key] - original[key]))
    for key in ("cycle_banned", "removal_rule", "rule_row", "banned_rows", "ux_guard_banned_rows",
                "ux_guard_event", "ux_guard_reason"):
        assert native["status"][key] == original["status"][key], (key, native["status"], original["status"])
    assert error < 2e-4, error
    return error


def run(client, upstream, weights, audit, seed, compact):
    import torch
    from infer import AdvisorEngine
    from spire.proto import parse_frame

    torch.set_num_threads(1)
    torch.set_num_interop_threads(1)
    hello = client.call({"op": "hello", "client": "SpireAdvisor/1.9.0"})
    assert hello["server_version"] == "1.9.0", hello
    flags = hello["reset_flags"]
    assert hello["selected_model"] == "auto"
    assert {m["character"]: m["tokenizer"]["reset_flags"] for m in hello["available_models"]} == {
        entry["model_character"]: entry["reset_flags"] for entry in audit.values()
    }
    frames = {}
    for role in ("silent", "defect", "regent", "necrobinder", "fool", "ironclad"):
        entry = audit[role]
        character = entry["model_character"]
        engine = AdvisorEngine(weights / entry["filename"], device="cpu", vocab_dir=upstream / "vocab", ux_guard=True)
        fixtures = dict(scenarios(seed, engine.model.vocab, character, max(engine.model.allowed_n_tables)))
        frames[character] = fixtures["combat"]
        request = dict(req_id=1, game="same-game-across-models", game_mode="STANDARD", reset_flags=flags)
        response = client.infer(**request, frame_bytes=fixtures["combat"])
        if flags != entry["reset_flags"]:
            assert response["error"] == "reset_flags_mismatch", response
            assert response["reset_flags"] == entry["reset_flags"], response
            assert response["model_character"] == character, response
        flags = entry["reset_flags"]
        max_error = 0.0
        elapsed = []
        previous_step = None
        for i, (name, payload) in enumerate(fixtures.items(), 2):
            params = dict(req_id=i, game=name, game_mode="STANDARD", reset_flags=flags, prev_action=-1)
            if name.startswith("reward_step_"):
                params.update(game="reward-trace", prev_step_id=previous_step,
                              prev_action=1 if previous_step == 23 else 0 if previous_step else -1)
                previous_step = parse_frame(payload).step_id
            start = time.perf_counter()
            native = client.infer(**params, frame_bytes=payload)
            elapsed.append((time.perf_counter() - start) * 1000)
            assert native["model_character"] == character and native["reset_flags"] == flags, native
            if compact and name in ("combat", "large_map"):
                assert native["token_slots"] == (64 if name == "combat" else 192), (character, name, native)
            try:
                max_error = max(max_error, compare(native, engine.infer(**params, frame_bytes=payload)))
            except AssertionError as exc:
                raise AssertionError(f"{character} {name}: {exc}") from exc
        print(f"PASS {character}: {len(fixtures)} OBS, max error {max_error:.3g}, "
              f"warm median {sorted(elapsed[1:])[len(elapsed[1:])//2]:.1f} ms", flush=True)

    picked = client.call({"op":"select_model", "model":"SILENT"})
    assert picked["ok"] and picked["selection_mode"] == "manual" and picked["reset_flags"] == 795
    mismatch = client.infer(90, "manual", frames["DEFECT"], reset_flags=795)
    assert not mismatch["ok"] and mismatch["character_mismatch"], mismatch
    selected = client.call({"op":"select_model", "model":"auto", "character":"DEFECT"})
    assert selected["ok"] and selected["selected_model"] == "auto" and selected["reset_flags"] == 6939
    assert client.infer(91, "manual", frames["DEFECT"], reset_flags=6939)["ok"]
    print("PASS model discovery, auto matching, observation negotiation, manual override and return to auto")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    for name in ("runtime", "upstream", "weights"):
        parser.add_argument(name, type=Path)
    args = parser.parse_args()
    runtime = args.runtime.resolve()
    sys.path.insert(0, str(args.upstream / "server"))
    from protocol import AdvisorClient

    audit_path = Path(__file__).resolve().parent.parent / "SpireNative-Model-Downloader/model-audit.json"
    audit = json.loads(audit_path.read_text())
    command = [runtime / "game_pilot", runtime / "raw_pilot", "--all-characters", "0"]
    with subprocess.Popen(command, stdout=subprocess.PIPE, text=True) as process:
        try:
            line = process.stdout.readline()
            assert "127.0.0.1:" in line, line
            port = int(line.split("127.0.0.1:", 1)[1].split("。", 1)[0])
            with AdvisorClient(port=port, timeout=20) as client:
                run(client, args.upstream, args.weights, audit, (runtime / "selftest.obs").read_bytes(),
                    (runtime / "ironclad-small-fp32.onnx").is_file())
        finally:
            process.terminate()
            process.wait(timeout=5)


if __name__ == "__main__":
    main()
