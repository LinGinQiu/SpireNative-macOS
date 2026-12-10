"""Stage the original Mod files from the pinned upstream player release."""

import argparse
import hashlib
import shutil
from pathlib import Path, PurePosixPath
from zipfile import ZipFile


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("archive", type=Path)
    parser.add_argument("output", type=Path)
    args = parser.parse_args()
    expected = "c6dcfa7fb4985b09f14fb635dc156ed46d46b3a5d18bb90c66b7eb9e996c1ead"
    if hashlib.sha256(args.archive.read_bytes()).hexdigest() != expected:
        raise SystemExit("SpireAdvisor v1.8.0 player release SHA-256 mismatch")

    package = "SpireAdvisor-v1.8.0-STS2-v0.114.0"
    prefix = (package, "mod", "SpireAdvisor")
    args.output.mkdir()
    with ZipFile(args.archive) as archive:
        for info in archive.infolist():
            parts = PurePosixPath(info.filename.replace("\\", "/")).parts
            if parts == (package, "LICENSE"):
                output = args.output / "LICENSE-SpireAdvisor.txt"
            elif parts[:3] == prefix and len(parts) > 3:
                output = args.output.joinpath(*parts[2:])
            else:
                continue
            if ".." in parts:
                raise ValueError(f"Invalid release path {info.filename}")
            if info.filename.endswith(("/", "\\")):
                output.mkdir(parents=True, exist_ok=True)
                continue
            output.parent.mkdir(parents=True, exist_ok=True)
            with archive.open(info) as source, output.open("xb") as target:
                shutil.copyfileobj(source, target)
            if output.suffix == ".sh":
                output.chmod(0o755)
    for relative in ("SpireAdvisor/SpireAdvisor.dll", "SpireAdvisor/SpireAdvisor.json", "LICENSE-SpireAdvisor.txt"):
        if not (args.output / relative).is_file():
            raise SystemExit(f"Incomplete release: {relative}")


if __name__ == "__main__":
    main()
