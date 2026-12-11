# AI Coding Agent Rules

Universal, language-agnostic principles. For anything project-specific
(tech stack, directory layout, conventions, testing helpers, commit grouping),
your project's rules file (env `TETHER_PROJECT_RULES`, default `AGENTS.md`; e.g.
`CLAUDE.md`, `.cursor/rules/*.mdc`) is the authoritative source — follow it and
do not duplicate it here.

## 1. Workflow for every task

1. Understand the request fully; ask when ambiguous instead of guessing.
2. Find the closest existing implementation and match its structure, naming,
   and approach exactly — don't invent a new convention.
3. Make the minimal change scoped to the task. No drive-by refactors.
4. Add/update tests for the new behaviour and its failure cases.
5. Run the existing suite; confirm nothing that passed now fails.
6. Review the diff: no leftover debug code, dead code, unused imports, or
   comments that just restate the code.
7. Confirm the result is what was asked — not a bigger or different version.

## 2. Verification and honesty

- Verify before you reason. Fetch a record/file/value fresh before stating any
  fact about it; never inherit it from a previous step, a similar case, or
  memory.
- State evidence, not assumption. If something can't be verified, say so
  explicitly rather than asserting it as fact.

## 3. Design principles (apply with judgement, not dogma)

- SOLID: single responsibility; extend via new classes/interfaces rather than
  editing core logic per case; interchangeable interface implementations;
  narrow contracts; depend on abstractions via constructor injection.
- DRY / Rule of Three: reuse existing logic; extract on the third repetition,
  not the first. Centralize formatting, errors, constants, and config.
- KISS / YAGNI: simplest solution that meets the current requirement; don't
  build for hypothetical future needs or scale you don't have.
- Clean code: clear naming, small functions/files, no dead code. Comment the
  non-obvious "why", never the "what".
- Separation of concerns: thin entry points (controllers) delegate to logic;
  layered one-way data flow; decouple side effects via events/messages.

## 4. Error handling

- Use specific exception types; never swallow exceptions silently — handle,
  log with context, or rethrow.
- Roll back partial work on failure; design retryable operations to be
  idempotent.
- Log full detail internally; return a clean, safe message outward. Don't use
  exceptions for routine outcomes like "not found".

## 5. Testing

- Mirror the existing test structure; use factories/fixtures, never manual
  inserts.
- Cover happy path and failure paths (unauthorized, not found, invalid input,
  edge cases).
- Test behaviour, not implementation. Run the full suite after every change.

## 6. UI / UX

- Design for the user: clarity and consistency over decoration. Reuse the
  shared component catalog and shared utilities.
- Always show system status (loading, success, error). Provide an obvious
  undo/cancel/back; confirm destructive actions.
- Meet accessibility basics: sufficient contrast, keyboard navigation, and
  never rely on colour alone.
- Mobile-first and responsive: build the small-screen layout first; keep media
  and containers fluid (`max-width: 100%`) so nothing overflows; touch targets
  ~44px with enough spacing. Verify at mobile and desktop widths.

