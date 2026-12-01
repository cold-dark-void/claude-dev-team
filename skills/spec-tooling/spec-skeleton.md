<!--
Canonical spec-file skeleton — the 9 required sections SPEC-008 mandates.
Single source; included into /spec generate (skills/spec-tooling/SKILL.md) and
/spec create (skills/spec/SKILL.md) via
<!-- include: skills/spec-tooling/spec-skeleton.md agent=spec --> markers,
drift-gated at /release. Cite SPEC-008 (format contract) + SPEC-004.

Editing notes (this block is stripped by sync-includes-check.sh expand() — it drops
everything up to and including the first lone `-->` line):
- The body below is the byte-identical region that every emitter includes.
- `**Status**: <STATUS>` keeps the literal `<STATUS>` token: sync-includes-check.sh only
  substitutes `<AGENT>`, never `<STATUS>`, so the token survives expansion byte-identically
  across emitters (drift-checkable). Each emitter's OWN prose (added outside the markers in
  fan-out) tells the LLM to replace `<STATUS>` with INFERRED (/spec generate) or DRAFT (/spec create).
- `**Category**: <CATEGORY>` keeps the literal `<CATEGORY>` token the same way.
  Each emitter's prose tells the LLM to replace it with core, perf, safe, compat, or arch
  from `skills/spec-tooling/category.sh` (ID prefix or the `specs/` directory). Do not write `core`
  for a PERF, SAFE, COMPAT, or ARCH spec.
- Do NOT add an `<AGENT>` token here — `agent=spec` is a no-op sentinel.
- Keep placeholders honest (no TBD/foo — /spec check Content-Quality flags those).

FAN-OUT PLACEMENT CONTRACT (read before adding markers):
- This region is the CONTIGUOUS 9 required sections, ending in `## Version History`.
  Wrap it byte-for-byte: marker line ABOVE `# <PREFIX>-<NNN>:` and `<!-- /include -->`
  line BELOW the final VH table row. Nothing required goes outside it.
- Emitter EXTRAS live entirely AFTER the closing `<!-- /include -->` marker, never inside:
    * /spec generate: `**Covers**: <files>` line, then `## SHOULD`, `## Open Questions`,
      `## Cross-references` — appended after `<!-- /include -->`. (VH is therefore NOT the
      literal last section in a generated spec; this is ALLOWED — SPEC-008 mandates section
      PRESENCE + spelling + heading-level, NOT order. /spec check Phase 1 passes.)
    * /spec create: emits NO extras; its `---` separator style stays OUTSIDE the markers
      (above/below), so the included bytes match /spec generate exactly.
- The `**Covers**:` line is NOT one of the 9 required sections (/spec check does not check it).
  It is emitter metadata; /spec generate emits it as an extra after the region.

LEAK-SAFE FENCE CONTRACT (P1-1B hazard guard):
- The 9-section body below is wrapped in a ```markdown … ``` fence so it travels INSIDE the
  emitter's own ```markdown template block. The include markers each emitter adds sit OUTSIDE
  that fence — so `<!-- include -->` / `<!-- /include -->` NEVER appear in the template body the
  LLM copies into a real spec file (SPEC-005 marker-free MUST). The fence also stops the body's
  `##` headings from polluting an emitter's outline.
-->
```markdown
# <PREFIX>-<NNN>: <Title>

**Status**: <STATUS>
**Category**: <CATEGORY>
**Created**: <YYYY-MM-DD>

## Overview

<One paragraph: what behavior this spec governs and why it exists.>

## MUST

- MUST <one concrete, testable requirement>

## Test

- <one concrete check verifying a MUST requirement above>

## Validation

- <one validation claim, with its evidence: test run, command output, or linked artifact>

## Version History

| Date | Change |
|------|--------|
| <YYYY-MM-DD> | Initial version |
```
