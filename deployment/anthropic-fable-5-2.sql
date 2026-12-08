-- Anthropic channel 8: add Claude Fable 5.2 (alias claude-fable -> claude-fable-5-2).
-- Upstream check 2026-12-08: GET /v1/models lists claude-fable-5-2; /v1/messages 200.
-- Prices: https://platform.claude.com/docs/en/about-claude/pricing, read 2026-12-08, USD/MTok:
-- input 8, output 40, cache hit 0.20, 5m cache write 10, 1h cache write 16; full 1M context at standard price.
BEGIN;
UPDATE channels SET models = models || ',claude-fable,claude-fable-5-2',
  model_mapping = (model_mapping::jsonb || '{"claude-fable": "claude-fable-5-2"}'::jsonb)::text
WHERE id = 8
  AND models = 'claude-sonnet,claude-opus,claude-sonnet-5-5,claude-opus-5-5,claude-haiku,claude-haiku-5-5';

INSERT INTO abilities ("group", model, channel_id, enabled, priority, weight, tag)
SELECT 'default', m, c.id, c.status = 1, c.priority, c.weight, c.tag
FROM channels c CROSS JOIN unnest(ARRAY['claude-fable','claude-fable-5-2']) m
WHERE c.id = 8
ON CONFLICT ("group", model, channel_id) DO NOTHING;

INSERT INTO options (key, value) VALUES ('billing_setting.billing_mode',
 '{"claude-fable":"tiered_expr","claude-fable-5-2":"tiered_expr"}')
ON CONFLICT (key) DO UPDATE SET value = (options.value::jsonb || EXCLUDED.value::jsonb)::text;

INSERT INTO options (key, value) VALUES ('billing_setting.billing_expr',
 '{"claude-fable":"tier(\"standard\", p * 8 + c * 40 + cr * 0.2 + cc * 10 + cc1h * 16)","claude-fable-5-2":"tier(\"standard\", p * 8 + c * 40 + cr * 0.2 + cc * 10 + cc1h * 16)"}')
ON CONFLICT (key) DO UPDATE SET value = (options.value::jsonb || EXCLUDED.value::jsonb)::text;
COMMIT;
