\set ON_ERROR_STOP on
-- Add Claude Haiku 5.5 to the "Anthropic Official" channel (type 14) with an
-- alias, mapping, abilities and list-price billing.
-- Prices: https://platform.claude.com/docs/en/about-claude/pricing (checked 2026-11-14).
--   prompt <= 100,000 tokens: in 0.10, out 0.50, cache read 0.01, 5m write 0.125, 1h write 0.20 ($/MTok)
--   prompt  > 100,000 tokens: in 0.50, out 2.50, cache read 0.05, 5m write 0.625, 1h write 1.00
-- The prompt length counts text + cache reads + cache writes, which is what
-- the billing variable `len` is for Claude models (pkg/billingexpr/expr.md).
BEGIN;
UPDATE channels SET
  models = 'claude-sonnet,claude-opus,claude-sonnet-5-5,claude-opus-5-5,claude-haiku,claude-haiku-5-5',
  model_mapping = '{"claude-sonnet": "claude-sonnet-5-5", "claude-opus": "claude-opus-5-5", "claude-haiku": "claude-haiku-5-5"}'
WHERE name='Anthropic Official' AND type=14;
INSERT INTO abilities ("group",model,channel_id,enabled,priority,weight,tag)
SELECT 'default',m,c.id,c.status=1,c.priority,c.weight,c.tag
FROM channels c CROSS JOIN unnest(ARRAY['claude-haiku','claude-haiku-5-5']) m
WHERE c.name='Anthropic Official'
ON CONFLICT ("group",model,channel_id) DO NOTHING;
INSERT INTO options(key,value) VALUES('billing_setting.billing_mode','{"claude-haiku": "tiered_expr", "claude-haiku-5-5": "tiered_expr"}')
  ON CONFLICT(key) DO UPDATE SET value=(options.value::jsonb || EXCLUDED.value::jsonb)::text;
INSERT INTO options(key,value) VALUES('billing_setting.billing_expr','{"claude-haiku": "len <= 100000 ? tier(\"standard\", p * 0.1 + c * 0.5 + cr * 0.01 + cc * 0.125 + cc1h * 0.2) : tier(\"long_context\", p * 0.5 + c * 2.5 + cr * 0.05 + cc * 0.625 + cc1h * 1)", "claude-haiku-5-5": "len <= 100000 ? tier(\"standard\", p * 0.1 + c * 0.5 + cr * 0.01 + cc * 0.125 + cc1h * 0.2) : tier(\"long_context\", p * 0.5 + c * 2.5 + cr * 0.05 + cc * 0.625 + cc1h * 1)"}')
  ON CONFLICT(key) DO UPDATE SET value=(options.value::jsonb || EXCLUDED.value::jsonb)::text;
COMMIT;
