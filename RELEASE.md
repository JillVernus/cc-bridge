# Release guide

A [local image build](DEVELOPMENT.md#local-docker-image) does not require a release, a tag or a push. Follow these steps only to distribute an image through GitHub Container Registry.

1. Review the changes and update `VERSION` and `CHANGELOG.md`. Run `make sync-version` to update `frontend/package.json`.
2. Verify the candidate from the repository root:

   ```bash
   (cd frontend && bun install --frozen-lockfile && bun run type-check && bun test)
   make build
   (cd backend-go && go test ./...)
   make -C backend-go vulncheck
   ```

3. Commit the reviewed changes, push to `main` and check the Vulnerability Scan for that commit.
4. From a clean checkout of that commit, run `./release.sh` only when authorized to publish. It pushes `main` and the version tag. The tag triggers the Docker workflow.
5. Verify the workflow and the published image in [GHCR](https://github.com/JillVernus/cc-bridge/pkgs/container/cc-bridge) before announcing it. A GitHub Release page is optional.
