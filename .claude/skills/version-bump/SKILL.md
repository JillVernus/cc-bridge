---
name: version-bump
description: Bump the project version, commit the change, and optionally tag and push a release.
---

# Version Bump Skill

Use this skill when the user asks to bump, release, or update the project version.

## Version File

- Path: `VERSION`
- Format: `vX.Y.Z`

## Flow

1. Read `VERSION`.
2. Compute the next version from `patch`, `minor`, `major`, or an explicit version.
3. Update `VERSION`.
4. Show `git status`.
5. Ask before committing unless the user explicitly requested commit automation.
6. Create and push a tag only when the user requests it.

## Commit Format

```bash
git commit -m "chore: bump version to vX.Y.Z"
```
