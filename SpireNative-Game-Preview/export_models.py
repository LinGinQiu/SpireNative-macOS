"""Export the six v2.1 checkpoints with synthetic role-specific validation observations."""

import argparse
import json
import subprocess
import sys
from pathlib import Path

from test_model_roster import scenarios


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("work", type=Path, help="directory containing the pinned upstream checkout at upstream/")
    parser.add_argument("weights", type=Path, help="directory containing the six original .pt checkpoints")
    parser.add_argument("output", type=Path, help="new directory for the verified ONNX graphs")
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
        export = output / role
        command = [
            sys.executable, "-B", src / "validate_fp32_graph.py", args.work,
            fixtures / "combat.obs", export, "--shape", "192", "64", "384", "256", "1024", "512",
            "--role", role, "--models-dir", args.weights,
        ]
        for name in ("combat_potion", "neow", "map", "card_reward", "shop"):
            command.extend(("--extra-obs", fixtures / f"{name}.obs"))
        log_file = output / f"{role}.log"
        with log_file.open("w") as log:
            result = subprocess.run(command, stdout=log, stderr=subprocess.STDOUT)
        if result.returncode:
            raise SystemExit(f"Export failed for {role}. See {log_file}")
        graph = export / f"{role}-fp32.onnx"
        graph.rename(output / graph.name)
        print(f"Verified {graph.name}", flush=True)


if __name__ == "__main__":
    main()
