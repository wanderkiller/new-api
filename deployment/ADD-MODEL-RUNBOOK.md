# Runbook: add a model to a New API channel (for a model/agent to follow)

Applies to this deployment: Docker compose at `/opt/new-api` (root-only), Postgres
container `new-api-postgres`, app container `new-api`, site in **self-use mode**.
Worked examples: `anthropic-haiku-5-5.sql` (Anthropic channel), Gemini on the Vertex
channel (channel 3). Never print or log channel keys, tokens or service-account JSON;
read them inside a script and pass them straight to the request.

## 0. Facts to know first

- `/opt/new-api` is root-only: use `sudo`, and remember that a shell glob inside
  `sudo ls /opt/new-api/backups/*.dump` is expanded by *your* shell and fails; use
  `sudo bash -c '...'`.
- Postgres has no published port. Run SQL as
  `sudo docker exec -i new-api-postgres sh -c 'psql -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB" -tA' < file.sql`.
  Without `-i` the stdin/heredoc is silently dropped and **nothing is applied**; always
  re-select the rows afterwards to confirm.
- Channels are in table `channels` (`models` = comma list, `model_mapping` = JSON text,
  `key` = secret, `type` 14 = Anthropic, 41 = Vertex). Routing is table `abilities`
  (`group, model, channel_id, enabled, priority, weight, tag`). A mapping alone does not
  enable a model: the name must be in `channels.models` **and** have an `abilities` row.
- The channel cache is in memory. After DB edits, restart: 
  `sudo docker compose --project-directory /opt/new-api -f /opt/new-api/docker-compose.yml restart new-api`
  and wait ~40 s for `healthy`.
- Self-use mode is on, so an unpriced model still works but is not billed. Still add a
  price for every model that should be metered.

## 1. Find the exact, current model ID and check it works upstream

- Anthropic: `GET https://api.anthropic.com/v1/models` (headers `x-api-key`,
  `anthropic-version: 2023-06-01`); use the newest ID of the family (e.g.
  `claude-haiku-5-5`, never a date-suffixed ID you remember). Then send one
  `/v1/messages` call with `max_tokens` small.
- Vertex: mint an OAuth token from the channel's service-account JSON (scope
  `cloud-platform`), `GET https://aiplatform.googleapis.com/v1beta1/publishers/google/models?listAllVersions=true`,
  then one `…/locations/global/publishers/google/models/<id>:generateContent` call per
  candidate. Use a generous `maxOutputTokens` (>=1024); thinking models can burn a
  small limit and return empty text. A 404 means the model is not available to that
  project: leave it out.
- Look at the existing channel row (without the key) and copy its conventions:
  `select id,name,type,models,model_mapping,priority from channels where id=…`.

## 2. Decide names

Follow the existing pattern: a short alias plus the canonical ID, both in `models`,
alias mapped to canonical in `model_mapping`
(`claude-haiku -> claude-haiku-5-5`, like `claude-sonnet`, `claude-opus`). Keep all
existing entries; only add.

## 3. Write the change as a SQL file and apply it

Put it in `deployment/` (keeps a record). Make it a single transaction and guard the
`UPDATE` with the old value so a re-run cannot clobber later edits. Pattern:

```sql
BEGIN;
UPDATE channels SET models='…existing…,new-alias,new-id',
  model_mapping='{…existing…, "new-alias": "new-id"}' WHERE id=<channel>;
INSERT INTO abilities ("group",model,channel_id,enabled,priority,weight,tag)
SELECT 'default',m,c.id,c.status=1,c.priority,c.weight,c.tag
FROM channels c CROSS JOIN unnest(ARRAY['new-alias','new-id']) m WHERE c.id=<channel>
ON CONFLICT ("group",model,channel_id) DO NOTHING;
-- billing (below)
COMMIT;
```

## 4. Billing

**Gate (repo `AGENTS.md`):** adding or changing a model price counts as touching billing.
Before writing any price, read `.agents/rules/billing.md` and `pkg/billingexpr/expr.md`
in full with the file-read tool (not grep or memory) and follow them: prices must be real
USD per million tokens taken from the published page, and must cover the context-length
thresholds and every cache category (`cr`, `cc`, `cc1h`). This runbook edits the
administrator's own pricing options in the database (an explicit override, mirrored in a
`deployment/*.sql` file); it does not edit `setting/billing_setting/builtin_billing.go`,
which is only for changing the code's built-in defaults. Writing the option via SQL skips
the compile and smoke-test that the admin API runs on save, so the end-to-end check in
step 6 is mandatory.

Options `billing_setting.billing_mode` (`{"<model>": "tiered_expr"}`) and
`billing_setting.billing_expr` (`{"<model>": "<expression>"}`). Merge into the existing
JSON, never replace it:
`value=(options.value::jsonb || EXCLUDED.value::jsonb)::text`. Add **both** the alias and
the canonical name with the same expression.

- Units are USD per million tokens. Variables: `p` text input, `c` output, `cr` cache
  read, `cc` 5-minute cache write, `cc1h` 1-hour cache write, `len` total input length
  for tier conditions (Claude: text + cache read + cache write). Use `len`, not `p`, in
  conditions. Reference: `pkg/billingexpr/expr.md`.
- Get prices from the vendor's pricing page, not from memory, and note the date in the
  SQL comment. Example (Haiku 5.5, prompt-length tiers):
  `len <= 100000 ? tier("standard", p * 0.1 + c * 0.5 + cr * 0.01 + cc * 0.125 + cc1h * 0.2) : tier("long_context", p * 0.5 + c * 2.5 + cr * 0.05 + cc * 0.625 + cc1h * 1)`
- If the price is unknown, say so and leave billing out; do not invent a number.

## 5. Back up before, restart after

- Before: `sudo /opt/new-api/scripts/backup-postgres.sh` (writes a dated `.dump` in
  `/opt/new-api/backups/`). Config-only edits are reversible with the old
  `models`/`model_mapping` values, but take the dump when billing options change.
- After applying: re-select `channels`, `abilities`, the options, then restart and wait
  for `healthy`; `curl -s http://127.0.0.1:3000/api/status` should show `success: true`.

## 6. Verify end to end through New API (not just upstream)

Use an active token from the `tokens` table read inside the script (never print it) and
send one small request for the alias and one for the canonical ID to
`/v1/messages` (Anthropic) or `/v1/chat/completions` (Gemini). Check:

- the response `model` is the canonical ID (mapping works);
- latest `logs` rows show the expected `channel_id`;
- `logs.quota` matches the expression: `quota ≈ cost_usd * 500000` (QuotaPerUnit), e.g.
  18 in + 4 out tokens on Haiku 5.5 = 0.0000038 USD ≈ 1.9 → logged 2;
  and `other` contains `"billing_mode":"tiered_expr"`.

## 7. Record it

Commit the SQL/doc on the deploy branch (`deploy-rc51`) and update `/opt/new-api/UPDATE.md`
if the pinned version or channel layout changed. Do not leave tokens, keys or request
bodies in the repo or in notes.
