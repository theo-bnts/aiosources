#!/usr/bin/env python3
"""Prepare release metadata; registry and GitHub writes stay in Actions."""

import argparse
import json
import re
from pathlib import Path


MARKER = "<!-- AIOSources image "
COMPONENT = r"[a-z0-9]+(?:[._-][a-z0-9]+)*"


def images(repository):
    if not isinstance(repository, str):
        raise ValueError("Invalid repository name")
    repository = repository.lower()
    if not re.fullmatch(COMPONENT + "/" + COMPONENT, repository):
        raise ValueError("Invalid repository name")
    return "ghcr.io/" + repository


def validate_revision(revision):
    if not isinstance(revision, str) or not re.fullmatch(r"[0-9a-f]{40}", revision):
        raise ValueError("Invalid release revision")


def preview(repository, revision, digest):
    ghcr = images(repository)
    validate_revision(revision)
    if not isinstance(digest, str) or not re.fullmatch(r"sha256:[0-9a-f]{64}", digest):
        raise ValueError("Invalid image digest")
    metadata = {"revision": revision, "digest": digest, "ghcr": ghcr}
    body = (
        "This preview passed the automated checks. Test it before marking this release stable.\n\n"
        "Test this exact image:\n\n```yaml\nimage: " + ghcr + "@" + digest + "\n```\n\n"
        "The `preview` tag follows the newest tested build. The full commit tag identifies this build.\n\n"
        "After testing, edit this release and clear **Set as a pre-release**. Publishing it as a stable "
        "release promotes this image to `latest` and `stable` on GHCR, without rebuilding it.\n\n"
        + MARKER + json.dumps(metadata, separators=(",", ":"), sort_keys=True) + " -->\n"
    )
    return "build-" + revision[:12], body


def promotion(event, revision):
    if not isinstance(event, dict):
        raise ValueError("Invalid release event")
    release = event.get("release", {})
    if not isinstance(release, dict):
        raise ValueError("Invalid release event")
    if release.get("prerelease") is not False or release.get("draft") is not False:
        raise ValueError("Only a published stable release can update stable tags")
    tag = release.get("tag_name", "")
    if not isinstance(tag, str) or not re.fullmatch(r"[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}", tag):
        raise ValueError("The release tag is not a valid container tag")
    if tag in ("latest", "stable", "preview") or re.fullmatch(r"[0-9a-f]{40}", tag):
        raise ValueError("The release tag is reserved for an image channel or commit")
    repository = event.get("repository", {})
    if not isinstance(repository, dict):
        raise ValueError("Invalid release repository")
    ghcr = images(repository.get("full_name", ""))
    validate_revision(revision)
    body = release.get("body") or ""
    if not isinstance(body, str):
        raise ValueError("Invalid release image record")
    matches = re.findall(re.escape(MARKER) + r"([^\n]+?) -->", body)
    if len(matches) != 1:
        raise ValueError("The release must contain exactly one verified image record")
    try:
        metadata = json.loads(matches[0])
    except ValueError:
        raise ValueError("Invalid release image record") from None
    if not isinstance(metadata, dict):
        raise ValueError("Invalid release image record")
    if (
        metadata.get("revision") != revision
        or metadata.get("ghcr") != ghcr
    ):
        raise ValueError("The image record does not match this repository and revision")
    digest = metadata.get("digest", "")
    if not isinstance(digest, str) or not re.fullmatch(r"sha256:[0-9a-f]{64}", digest):
        raise ValueError("Invalid image digest")
    return {"ghcr": ghcr, "digest": digest, "tag": tag}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("command", choices=("images", "preview", "promotion"))
    parser.add_argument("--repository", default="")
    parser.add_argument("--revision", required=True)
    parser.add_argument("--digest", default="")
    # Already-installed workflows can pass the retired option during rollout.
    # It is never read or emitted, so it cannot enable another registry.
    parser.add_argument("--codeberg", help=argparse.SUPPRESS)
    parser.add_argument("--event", type=Path)
    parser.add_argument("--body", type=Path)
    parser.add_argument("--output", type=Path, required=True)
    args = parser.parse_args()
    try:
        validate_revision(args.revision)
        if args.command == "images":
            ghcr = images(args.repository)
            tags = [ghcr + ":" + tag for tag in ("preview", args.revision)]
            result = {"tags": ",".join(tags), "ghcr": ghcr}
        elif args.command == "preview":
            if args.body is None:
                raise ValueError("--body is required for preview")
            tag, body = preview(args.repository, args.revision, args.digest)
            args.body.write_text(body, encoding="utf-8")
            result = {"release_tag": tag}
        else:
            if args.event is None:
                raise ValueError("--event is required for promotion")
            result = promotion(json.loads(args.event.read_text(encoding="utf-8")), args.revision)
        with args.output.open("a", encoding="utf-8") as output:
            for key, value in result.items():
                output.write(key + "=" + value + "\n")
    except (ValueError, OSError) as error:
        # Never print the release payload, registry credentials or an event body.
        reason = str(error) if type(error) is ValueError else "Invalid or unavailable release metadata"
        parser.exit(1, reason + ".\n")


if __name__ == "__main__":
    main()
