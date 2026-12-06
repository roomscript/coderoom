# Bill: approve clean GET screening regardless of redirect capability

Status: agreed policy change and implementation handoff, 2026-12-06. No
production code changed by Ada for this handoff.

## Outcome and acceptance

Screen the reported outbound URL and explicit headers/body for possible secrets.
Redirect capability alone must not trigger manual review. A complete clean scan
automatically approves once; findings and screening failures still ask the human
with the existing safe explanation and redacted finding summary.

Example: a Claude WebFetch of an ordinary documentation URL, normalized with
FollowsRedirects=true, reaches Gitleaks. A clean result bypasses the manual FIFO.
The same redirect-capable operation with a reported token produces an informed
manual request. No actual fetch is made by policy evaluation.

This supersedes only the redirect-specific eligibility decision in
[the GET review handoff](get-review-handoff.md). That increment's human review
fallback, findings presentation and cancellation contracts remain in effect.
The human accepts that unreported subsequent destinations and implicit backend
transport data are outside this screening. Do not claim that a clean result
proves no sensitive data can be sent, or that Gitleaks recognizes every secret.

## Read first and observed code

Read AGENTS.md, docs/code-review.md, concept.md, architecture.md,
approval-policy-test-cases.md and get-review-handoff.md. Inspect current source
before changing tests; earlier characterization tests deliberately encoded the
old redirect restriction.

- `internal/approval/get.go`: `getInput` rejects FollowsRedirects before scanning;
  `evaluateHTTP` otherwise already implements clean approval and human fallback.
- Claude `approvalRequestFor` correctly retains FollowsRedirects=true for WebFetch.
- Curl normalization sets the same flag for `-L`/supported equivalent forms.
- `internal/session/approval_policy.go` prepends review warnings and uses the
  existing manual FIFO. The current generic incomplete warning mentions redirects.
- Policy, Session and Claude tests currently expect redirect-capable inputs to
  require review with zero scanner calls. These expectations must change.

## Smallest implementation

1. Remove FollowsRedirects as a disqualifier in GET input validation. Keep the
   flag and honest adapter evidence; do not make adapters pretend redirects are
   disabled. Apply the same rule to structured GET, Claude WebFetch and supported
   literal curl with redirect following, using the existing shared evaluator.
2. Preserve all other eligibility checks: valid HTTP(S) URL, GET method,
   non-dynamic reported input, byte/decoding limits, suppression handling,
   isolated scanner configuration, report validation and process cleanup.
   Keep shell wrapper/cwd/executable and curl configuration checks. Redirect
   permission does not authorize unknown implicit curl configuration or options.
3. Keep scanner results unchanged: clean approves once; possible secret, missing
   scanner, scanner failure/timeout and incomplete data request manual review.
   Remove the suggestion that redirect capability caused incomplete validation
   from the generic warning; describe unvalidated outbound data instead.
4. No domain allowlist, redirect interception, network probe, new setting or
   special-case documentation hostname. No WebSearch policy change: this work
   concerns GET/WebFetch and the shared supported curl path.

## Ownership and lifetime

The evaluator screens bytes without performing HTTP. The scanner owns bounded
subprocess lifetime and temporary-file cleanup. Session remains decision
authority: a clean result returns accept-once only when the backend offers it;
Review joins the existing FIFO and retains its manual history on activation.
The UI renders the same request and existing finding information.

Keep owning-context checks before commitment/manual admission. Cancellation,
backend departure and shutdown withdraw pending work through existing cleanup;
a scanner-local timeout while the request is live still asks. A committed choice
does not imply delivery or execution success and is not rewritten by a later
cancellation. Keep callbacks outside locks. This change adds no state, worker,
queue, callback or migration path.

## Verification

- Table-drive equivalent GET inputs with FollowsRedirects false/true. Both must
  reach the fake scanner with the reported URL and explicit header/body data
  intact. Assert those fields rather than equality of serialized bytes, since
  the metadata flag differs. Clean results approve; findings require review.
- Extend Session coverage: redirect-capable clean input bypasses the manual
  listener and returns accept-once; redirect-capable findings activate exactly
  one manual request and honor human accept/decline with existing redacted
  details. Do not leave the old zero-scan redirect characterization in place.
- Keep missing-scanner, scanner-error/timeout, malformed URL, dynamic input,
  suppression and size/decode-limit regressions. None may silently approve.
- Update the Claude-through-Session fake response test: inject deterministic
  scanner behavior rather than depending on whether Gitleaks is installed on
  the test machine. Use existing construction options/test seams; avoid a new
  production scanner-configuration API solely for the test. A fake installed
  scanner executable is an existing pattern. Verify clean WebFetch produces
  allow without a prompt, while a finding still follows human accept/decline.
- Cover supported `curl -L` through command parsing to scanning with a known
  configuration. Unknown config, unsupported shell syntax and cwd still ask.
- Reuse cancellation/shutdown and presentation tests; no live model or HTTP
  calls are required. Run focused approval/Session/Claude tests, make pre-commit,
  integration-tag lint when tagged tests change, and git diff --check. Run
  installed-scanner checks separately if available. Follow Snap instructions.

## Documentation and boundaries

Update current policy tables, architecture and approval backlog to remove the
claim that redirect interception is required for automatic GET approval. Mark
prior redirect-only review instructions as superseded; preserve historical
evidence. Record that scanning covers reported outbound data and does not inspect
subsequent redirects or response content. Discuss docs/for-humans changes first.

Keep this separate from grants.tsv, automatic history #81, persistent audit #82,
scanner vocabulary expansion and backend permission settings. Leave staging and
commits to the human.
