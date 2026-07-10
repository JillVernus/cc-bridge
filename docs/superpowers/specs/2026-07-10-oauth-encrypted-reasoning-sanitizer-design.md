# OAuth Encrypted Reasoning Sanitizer Design

## Problem

When a Responses conversation moves from a non-OAuth upstream to Codex OAuth,
the shared sanitizer removes `encrypted_content` from nested reasoning content
but leaves the reasoning object behind. OAuth then rejects the incomplete object
with `missing_required_parameter`.

## Design

For OAuth requests, remove an entire nested `content` item when it carries
non-empty `encrypted_content`, regardless of the provider-specific item type.
For top-level `input`, continue removing only encrypted `reasoning` items. Use
the existing shared sanitizer so HTTP and WebSocket requests receive the same
behavior while ordinary text, image, and tool content remain intact.

Alternatives rejected:

- Preserve encrypted reasoning from the previous upstream: OAuth compatibility
  is not guaranteed and the existing sanitizer intentionally excludes it.
- Require a new conversation on every provider switch: safe as a workaround,
  but it does not make CC-Bridge handle existing conversation history correctly.

## Validation

Add one regression case containing both nested encrypted reasoning and ordinary
text content. It must prove that the reasoning item is removed, the ordinary
content remains, and the same sanitizer behavior is used by WebSocket payloads.
Run the focused handler tests followed by the backend test suite.
