-- Vertex channel 3: add gemini-4-neon and price the Gemini 4 family.
-- Prices: https://cloud.google.com/vertex-ai/generative-ai/pricing, read 2026-12-08,
-- Standard tier, Global region (channel 3 region = global), USD per 1M tokens.
-- No context-length tiers on that page. Output includes reasoning tokens.
-- Carbon/Argon use the prices "starting December 1, 2026".
-- Cache write prices take effect 2027-01-12 (Neon/Hydrogen only); not billed yet.
-- Upstream check 2026-12-08 (global generateContent): neon/hydrogen/carbon/argon 200;
-- neon-cyber-permissive and gemini-4-live 404 for this project.
BEGIN;
UPDATE channels SET models = models || ',gemini-4-neon'
WHERE id = 3
  AND models = 'gemini-3.8-flash-vertex,gemini-flash,gemini-3.8-flash,gemini-3.7-flash,gemini-3.6-flash,gemini-3.5-flash,gemini-3.5-flash-lite,gemini-3.1-flash-lite,gemini-3.1-pro-preview,gemini-3-flash-preview,gemini-4-argon,gemini-4-carbon,gemini-4-hydrogen';

INSERT INTO abilities ("group", model, channel_id, enabled, priority, weight, tag)
SELECT 'default', m, c.id, c.status = 1, c.priority, c.weight, c.tag
FROM channels c CROSS JOIN unnest(ARRAY['gemini-4-neon','gemini-4-hydrogen','gemini-4-carbon','gemini-4-argon']) m
WHERE c.id = 3
ON CONFLICT ("group", model, channel_id) DO NOTHING;

INSERT INTO options (key, value) VALUES ('billing_setting.billing_mode',
 '{"gemini-4-neon":"tiered_expr","gemini-4-hydrogen":"tiered_expr","gemini-4-carbon":"tiered_expr","gemini-4-argon":"tiered_expr"}')
ON CONFLICT (key) DO UPDATE SET value = (options.value::jsonb || EXCLUDED.value::jsonb)::text;

INSERT INTO options (key, value) VALUES ('billing_setting.billing_expr',
 '{"gemini-4-neon":"tier(\"base\", p * 3 + c * 15 + cr * 0.15)","gemini-4-hydrogen":"tier(\"base\", p * 1.5 + c * 7.5 + cr * 0.075)","gemini-4-carbon":"tier(\"base\", p * 4 + c * 20 + cr * 0.2)","gemini-4-argon":"tier(\"base\", p * 4 + c * 20 + cr * 0.2)"}')
ON CONFLICT (key) DO UPDATE SET value = (options.value::jsonb || EXCLUDED.value::jsonb)::text;
COMMIT;
