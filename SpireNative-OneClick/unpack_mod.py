"""Stage the original Mod files from the pinned upstream player release."""

import argparse
import hashlib
import shutil
import sys
from pathlib import Path, PurePosixPath
from zipfile import ZipFile

sys.path.insert(0, str(Path(__file__).resolve().parent.parent / "SpireNative-Game-Preview"))
from upstream_release import PACKAGE, PACKAGE_SHA256


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("archive", type=Path)
    parser.add_argument("output", type=Path)
    args = parser.parse_args()
    if hashlib.sha256(args.archive.read_bytes()).hexdigest() != PACKAGE_SHA256:
        raise SystemExit(f"{PACKAGE} player release SHA-256 mismatch")

    prefix = (PACKAGE, "mod", "SpireAdvisor")
    args.output.mkdir()
    with ZipFile(args.archive) as archive:
        for info in archive.infolist():
            parts = PurePosixPath(info.filename.replace("\\", "/")).parts
            if parts == (PACKAGE, "LICENSE"):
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
