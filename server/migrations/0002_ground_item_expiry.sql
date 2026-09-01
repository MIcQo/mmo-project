-- Ground items now expire. The column already existed and was written but never
-- enforced, so every drop made before this migration has expires_at NULL and
-- would lie on the ground forever.
--
-- NULL keeps its meaning -- never expires -- because the sweep and the boot
-- filter both treat it that way, and nothing in the game creates such a row any
-- more. The backfill below is what clears the drops already out there.
--
-- The interval is a literal: a migration cannot read MMO_GROUND_ITEM_TTL, and
-- pinning today's default here would be a lie the moment it is reconfigured.
-- Anything already on the ground has been there since before expiry existed, so
-- it is dated from when it fell rather than given a fresh lease.
UPDATE ground_items
SET expires_at = spawned_at + INTERVAL '5 minutes'
WHERE expires_at IS NULL;

COMMENT ON COLUMN ground_items.expires_at IS
    'When this drop despawns. NULL means never. The owning zone sweeps its own '
    'entities on the tick and deletes the row; anything that expired while the '
    'server was down is cleared at boot before hydration.';
