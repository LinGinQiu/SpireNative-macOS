"""Pinned upstream inputs for the v0.115.0 native packages."""

import subprocess
import sys

GAME = "v0.115.0"
ADVISOR = "1.9.0"
COMMIT = "e4e55d5c72b6e3ef425ffd2249d6d971ad799e6a"
PACKAGE = f"SpireAdvisor-v{ADVISOR}-STS2-{GAME}"
PACKAGE_SHA256 = "535f0d13cb6ba81ae1c970c23f01cdf7ad34c0d748e78d99faf06423a000e9c9"


def check_upstream(directory):
    commit = subprocess.check_output(["git", "-C", directory, "rev-parse", "HEAD"], text=True).strip()
    if commit != COMMIT:
        raise ValueError(f"Expected SpireAdvisor v{ADVISOR} ({COMMIT}), found {commit}")
    return commit


if __name__ == "__main__":
    check_upstream(sys.argv[1])
