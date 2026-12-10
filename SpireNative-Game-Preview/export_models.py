"""Export the six v2.1 checkpoints with synthetic role-specific validation observations."""

import argparse
import hashlib
import json
import subprocess
import sys
from pathlib import Path

from test_model_roster import scenarios


def share_weights(full_graph, compact_graph, output):
    import onnx
    from onnx.external_data_helper import set_external_data

    weights = output / full_graph.with_suffix(".weights").name
    compact_name = full_graph.stem.removesuffix("-fp32") + "-small-fp32.onnx"
    locations = {}
    with weights.open("xb") as data:
        for graph, name in ((full_graph, full_graph.name), (compact_graph, compact_name)):
            model = onnx.load(graph)
            for tensor in model.graph.initializer:
                if len(tensor.raw_data) < 4096:
                    continue
                payload = tensor.raw_data
                digest = hashlib.sha256(payload).digest()
                if digest not in locations:
                    # Keep shared tensors page-aligned for memory mapping.
                    data.write(bytes(-data.tell() % 4096))
                    locations[digest] = data.tell()
                    data.write(payload)
                set_external_data(tensor, weights.name, offset=locations[digest], length=len(payload))
                tensor.ClearField("raw_data")
            onnx.save(model, output / name)
    for name in (full_graph.name, compact_name):
        onnx.checker.check_model(output / name)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("work", type=Path, help="directory containing the pinned upstream checkout at upstream/")
    parser.add_argument("weights", type=Path, help="directory containing the six original .pt checkpoints")
    parser.add_argument("output", type=Path, help="new directory for the verified ONNX graphs")
    parser.add_argument("--compact", action="store_true", help="export two input sizes per role with shared weights")
    args = parser.parse_args()
    upstream = args.work.resolve() / "upstream"
    commit = subprocess.check_output(["git", "-C", upstream, "rev-parse", "HEAD"], text=True).strip()
    if commit != "66b1322b3075e1e424f16dd48362c735d384dc7e":
        raise SystemExit("Expected the pinned SpireAdvisor v1.8.0 checkout")
    sys.path.insert(0, str(upstream / "server"))
    from spire.schema import ResetFlag, n_tables_for
    from spire.vocab import Vocab

    vocab = Vocab.load(upstream / "vocab/vocab.json")
    src = Path(__file__).resolve().parent
    audit = json.loads((src.parent / "SpireNative-Model-Downloader/model-audit.json").read_text())
    seed = (src / "mac-launcher/selftest.obs").read_bytes()
    output = args.output.resolve()
    output.mkdir()
    for role, entry in audit.items():
        flags = ResetFlag(entry["reset_flags"])
        tables = n_tables_for(
            bool(flags & ResetFlag.FORECAST),
            bool(flags & ResetFlag.CALC),
            structured_obs=bool(flags & ResetFlag.STRUCTURED_REFS),
            public_inputs_v2=bool(flags & ResetFlag.PUBLIC_INPUTS_V2),
        )
        frames = dict(scenarios(seed, vocab, entry["model_character"], tables))
        fixtures = output / "fixtures" / role
        fixtures.mkdir(parents=True)
        for name, payload in frames.items():
            (fixtures / f"{name}.obs").write_bytes(payload)
        shapes = [(role, ("192", "64", "384", "256", "1024", "512"))]
        if args.compact:
            shapes.append((f"{role}-small", ("64", "32", "192", "128", "256", "128")))
        for profile, shape in shapes:
            command = [
                sys.executable, "-B", src / "validate_fp32_graph.py", args.work,
                fixtures / "combat.obs", output / profile, "--shape", *shape,
                "--role", role, "--models-dir", args.weights,
            ]
            names = ["combat_potion", "neow", "card_reward", "shop"]
            if profile == role:
                names.append("map")
            for name in names:
                command.extend(("--extra-obs", fixtures / f"{name}.obs"))
            log_file = output / f"{profile}.log"
            with log_file.open("w") as log:
                result = subprocess.run(command, stdout=log, stderr=log)
            if result.returncode:
                raise SystemExit(f"Export failed for {profile}. See {log_file}")
        graph = output / role / f"{role}-fp32.onnx"
        if args.compact:
            share_weights(graph, output / f"{role}-small" / graph.name, output)
        else:
            graph.rename(output / graph.name)
        print(f"Verified {role} model assets", flush=True)


if __name__ == "__main__":
    main()
