# Contributing

Bug reports, usability feedback, documentation improvements and reviewed fixes are welcome.

- Explain what you expected, what happened and which version you used. Include minimal reproduction steps and screenshots when useful.
- Remove personal data, passwords, API keys, installation links and private announce URLs from every report.
- Do not submit real source definitions, content-site directories, production captures or database dumps. Examples and tests must use synthetic data and fictitious addresses.
- Keep changes focused, consistent with the existing interface and covered by appropriate checks. Describe the user-visible behavior and how it was verified in your pull request.
- Preserve copyright, attribution and third-party license notices when reusing code or assets.

Report vulnerabilities through the [private security process](SECURITY.md), not public issues. Community help on [Discord](https://discord.gg/BeWXEDsuQK) is in French only.

## Publishing a stable release

1. Wait for CI to pass on `main`. Test `ghcr.io/theo-bnts/aiosources:<full-commit-sha>` and keep that commit SHA. The `:preview` tag can move while you test.
2. In GitHub Releases, create a tag such as `v2.8.0` on that exact commit, add the release notes and publish the release as stable. Leave **Set as a pre-release** unchecked.
3. Check **Promote stable image** in Actions. It verifies the source repository and commit on both Linux architectures, then promotes that image by digest to `:2.8.0`, `:stable` and `:latest` without rebuilding it.

Builds on `main` publish Docker images only. GitHub releases and Git tags are reserved for stable versions.
