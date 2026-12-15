#!/usr/bin/env python3
"""Resolve GHCR tags and verify the image being promoted by GitHub Actions."""

import argparse
import json
import re
from pathlib import Path


COMPONENT = r"[a-z0-9]+(?:[._-][a-z0-9]+)*"


def images(repository, revision):
    if not isinstance(repository, str) or not re.fullmatch(COMPONENT + "/" + COMPONENT, repository.lower()):
        raise ValueError("Invalid repository name")
    if not isinstance(revision, str) or not re.fullmatch(r"[0-9a-f]{40}", revision):
        raise ValueError("Invalid release revision")
    ghcr = "ghcr.io/" + repository.lower()
    return {"ghcr": ghcr, "commit_image": ghcr + ":" + revision}


def promotion(event, revision):
    if not isinstance(event, dict) or not isinstance(event.get("release"), dict):
        raise ValueError("Invalid release event")
    release = event["release"]
    if release.get("prerelease") is not False or release.get("draft") is not False:
        raise ValueError("Only a published stable release can update stable tags")
    tag = release.get("tag_name")
    if not isinstance(tag, str) or not re.fullmatch(r"v?[0-9]+\.[0-9]+\.[0-9]+", tag) or len(tag) > 128:
        raise ValueError("Use a stable version tag such as v2.8.0")
    repository = event.get("repository")
    if not isinstance(repository, dict):
        raise ValueError("Invalid release repository")
    return {**images(repository.get("full_name"), revision), "tag": tag.removeprefix("v")}


def verify_image(configs, repository, revision):
    """Check Buildx's platform-specific image configs before moving any stable tags."""
    images(repository, revision)
    if not isinstance(configs, dict) or set(configs) != {"linux/amd64", "linux/arm64"}:
        raise ValueError("The tested image must contain Linux amd64 and arm64")
    for platform, image in configs.items():
        os_name, architecture = platform.split("/")
        if not isinstance(image, dict) or image.get("os") != os_name or image.get("architecture") != architecture:
            raise ValueError("Image platform mismatch")
        config = image.get("config")
        labels = config.get("Labels") if isinstance(config, dict) else None
        if not isinstance(labels, dict) or labels.get("org.opencontainers.image.revision") != revision:
            raise ValueError("Image revision does not match the release commit")
        source = labels.get("org.opencontainers.image.source")
        if not isinstance(source, str) or source.lower() != "https://github.com/" + repository.lower():
            raise ValueError("Image source does not match the release repository")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest="command", required=True)
    names = commands.add_parser("images")
    release = commands.add_parser("promotion")
    verify = commands.add_parser("verify")
    for command in (names, release, verify):
        command.add_argument("--revision", required=True)
    for command in (names, release):
        command.add_argument("--output", type=Path, required=True)
    for command in (names, verify):
        command.add_argument("--repository", required=True)
    release.add_argument("--event", type=Path, required=True)
    verify.add_argument("--image", type=Path, required=True)
    args = parser.parse_args()
    try:
        if args.command == "verify":
            verify_image(json.loads(args.image.read_text(encoding="utf-8")), args.repository, args.revision)
            return
        if args.command == "images":
            result = images(args.repository, args.revision)
        else:
            result = promotion(json.loads(args.event.read_text(encoding="utf-8")), args.revision)
        with args.output.open("a", encoding="utf-8") as output:
            for key, value in result.items():
                output.write(key + "=" + value + "\n")
    except (ValueError, OSError) as error:
        reason = str(error) if type(error) is ValueError else "Invalid or unavailable release metadata"
        parser.exit(1, reason + ".\n")


if __name__ == "__main__":
    main()
