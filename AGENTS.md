# Cocogem Development Guide

Keep this file limited to durable iron laws, architectural invariants, and truth-source pointers. Product behavior, UI details, and acceptance criteria belong in `docs/product.md`.

## Truth Sources

- Shipped behavior, UI layout, and acceptance criteria: `docs/product.md`. Update it only after verifying shipped behavior; never describe proposals or fixture-only runs as shipped.
- Unified collaboration, worktree, permission, and skills contract: `docs/2026-11-13-unified-collaboration-and-engineering-skills.md` (supersedes archived redesign docs under `docs/archive/`).
- Memory and recursive self-improvement roadmap (next iteration, proposal only): `docs/2026-12-16-memory-and-recursive-self-improvement.md`.
- Project website (`site/`, built by `scripts/build-site.mjs` and deployed via `.github/workflows/deploy-pages.yml` to `https://acsunday.github.io/cocogem/`): whenever a change adds, removes, or materially alters user-facing capabilities, CLI integrations, default members/skills, architecture, setup steps, or UI screenshots, explicitly check whether the website (`site/index.html`, `site/i18n.js`, `site/docs.html`, `site/docs.js`, or staged files in `scripts/build-site.mjs`) needs updates and update it in the same change (keep `zh` and `en` in sync and pass `node --test scripts/site.test.mjs`).

## Product & UX Iron Laws

- Cocogem handles complex work internally so the user gets a simple, low-cognitive-load product (`docs/product.md`, `README.md`). Never push system complexity onto the user.
- **Ban over-engineered, ops-console designs**: do not build engineer-facing admin panels, manual multi-step forms for work the agent should automate, cluttered action bars, or primary views cluttered with internal jargon (generations, digests, batch tables, state-machine terms), raw hashes, unlocalized system prompts, or raw filesystem paths.
- **Protect user attention**: user attention is scarce and precious. Prefer quiet background work and natural conversation entry points; ask the user to act only when real human judgment is required, using plain language that a non-engineer can understand and decide in seconds.
- **Progressive disclosure over UI sprawl**: show only goals, plain-language outcomes, and essential actions by default. Keep diffs, execution traces, metrics, and diagnostics folded behind opt-in details, and do not add new top-level navigation tabs, dashboards, or generic approval queues when the workflow fits existing surfaces.
- **Minimize ongoing maintenance burden**: defaults, habits, and self-improvement should adapt globally to the user's working style with minimal clicks, keeping per-project overrides as narrow exceptions rather than manual upkeep.

## Architecture Iron Laws

- Follow the five-layer unidirectional dependency graph: `L1 httpapi/web -> L2 app/* -> L3 context/session/skill -> L4 adapter/tool/worktree/security -> L5 domain/storage`.
- `internal/domain/*` must stay free of OS, HTTP, SQL, and image IO.
- `internal/httpapi` delegates all write transactions to `internal/app/*`; `cmd/contract` reflects only `internal/httpapi/dto`.
- `internal/adapter/*` and `internal/tool/*` share `internal/security/{pathscope,shellast,sandbox}` without duplicating Seatbelt/bwrap, symlink, or POSIX shell-AST (`mvdan.cc/sh/v3/syntax`) logic.
- Frontend feature modules live in `web/src/features/*` and call typed helpers in `web/src/api/` (no bare `api(...)` calls outside `web/src/api/`).
- Keep command entry points in `cmd/`, implementation in `internal/`, and co-located behavioral tests. The Web workspace is the only product surface (no standalone terminal mode).
- Go 1.26.9+ (1.26 line), standard library HTTP, and explicit constructor injection. Use `cc-skills-golang:golang-how-to` when applicable.

## Security, Permissions & Session Iron Laws

- Reuse existing local CLI credentials, provider, endpoint, and model settings; Web password auth is independent of CLI login. Never commit credentials, captured user data, databases, or build output.
- Never delete or rewrite user native CLI session directories (`CODEX_HOME`, `CLAUDE_CONFIG_DIR`). Review and QA steps reuse managed resumable sessions against the stable shared working root; only unmanaged runs without a `SessionKey` opt out of native history. Revocation seals only Cocogem's ledger.
- Permission mode is global and two-tier: `workspace_autonomous` (default) and `full_access`. `plan_only: true` is strictly read-only. Sensitive paths require one-shot `Risk="sensitive_path"` acknowledgement. Never store broad root grants (`/`, `$HOME`, `/Users`, top-level `/tmp`). Never auto-replay uncertain native effects.
- Independent review and testing (`reviewer` / `critic` / `qa`) cannot be the author and runs directly in the shared candidate worktree or bound workspace governed by `step.ReadOnly` and the global permission mode, keeping `submit_review_verdict`, `rework_rounds` limits, and PR-mode `RecordPRSnapshot`.
- Attachments and deliverables live under `$COCOGEM_DATA_DIR/io/<scope>/{inputs,outputs}`, never inside code candidates.

## Skills & Evolution Policy

- Built-in skills live under top-level `skills/` (`skills/embed.go` + `internal/skill`), with cross-skill references in `skills/_shared/references/` (readable via `read_skill(skill_id="_shared")`).
- Built-in skill count and body line count are flexible (no hardcoded 10-skill or 90-line cap). Add, refine, merge, or retire skills based on real system benefit, and remove rules that add noise without value.
- Keep always-loaded `description` concise (`Use when` / `Not for` / `Output` within 240 chars), zero brand/CLI/member/handle bindings, zero dead relative Markdown links, and a 64 KiB body safety limit.
- Project skills (`.agents/skills/<id>/SKILL.md`) and user skills are read-only, non-shadowing, and enforce symlink and sensitive-path checks. `Settings.SkillIDs` is the single built-in enablement source; runs freeze skill selections and versions at admission.
- Carrier discipline: put mechanically verifiable invariants in code, tests, or guards; collaboration methods and real failure lessons in skills; and product behavior details in `docs/product.md`.

## Collaboration & Convergence

- Use the single dynamic collaboration kernel via scoped MCP (`handoff_task`, `submit_review_verdict`, `submit_delivery`, `promote_to_task`, `read_skill`, `list_history`/`read_context`). Plain assistant `@` text never dispatches work.
- `submit_review_verdict` separates optional `non_blocking_notes` (max 5, with `approved`) from required evidence-backed `blocking_issues` (1–3 items for `changes_requested`, categories `bug | regression | missing_requirement | broken_test | in_scope_security`).
- Round 2+ reviews enter convergence mode and verify only prior `blocking_issues` and new regressions. Default `rework_rounds` is `2` (configurable or `0` = unlimited).
- Production diff expansion (excluding test files) uses a two-stage brake: yellow injects objective stats for internal self-trimming; red stops further rework relays with a two-option closing note (`keep` vs `simplify`).
- Use the risk-tiered fast lane for bounded, reversible, independently verifiable changes that do not touch permissions, persisted data/schemas, external/API contracts, or core foundations. Escalate to the user only for direction/requirement changes, irreversible external effects, real security/permission/data risks, or unrecoverable convergence failure.

## Verification & Commits

- Implement each feature with behavioral tests; commit only after checks pass. Keep API/OpenAPI (`make check-contract`), frontend generated types, fixtures, and tests in sync.
- Never mark real-provider, OS isolation, or platform verification complete based on fake or fixture-only tests.
- Write commit messages, PR titles, and PR descriptions in English using scoped Conventional Commits `<type>(<scope>): <imperative summary>` (`feat`, `fix`, `refactor`, `perf`, `test`, `docs`, `build`, `ci`, `chore` + primary package/subsystem scope, no trailing period).
