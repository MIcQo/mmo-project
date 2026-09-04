-- Stackable items were declared stackable in items.yaml from the beginning and
-- never treated as such: every pickup took a fresh slot, so thirty-five Bone
-- Fragments occupied thirty of a character's forty-five slots and bags filled
-- with one material. PickupGroundItem merges them now; this folds the rows that
-- accumulated before it did.
--
-- The vnum list is a snapshot of the items marked `stackable: true` in
-- server/data/protos/items.yaml at this migration. The database has no notion
-- of stackability -- that is content, and the server passes it in per pickup --
-- so the list is spelled out here rather than derived. An item marked stackable
-- after this migration keeps whatever rows it already had; nothing new
-- accumulates, because the pickup path no longer creates duplicates.
--
-- Counts are preserved exactly: each character keeps the same number of units
-- of each vnum, gathered into the lowest slot they already occupied.
WITH stackable(vnum) AS (
    VALUES (101), (103), (201)
),
folded AS (
    SELECT i.owner_char_id,
           i.vnum,
           min(i.slot)  AS keep_slot,
           min(i.id)    AS keep_id,
           sum(i.count) AS total
    FROM item_instances i
    JOIN stackable s ON s.vnum = i.vnum
    WHERE i.owner_char_id IS NOT NULL
    GROUP BY i.owner_char_id, i.vnum
    HAVING count(*) > 1
)
UPDATE item_instances t
SET count = f.total, slot = f.keep_slot
FROM folded f
WHERE t.id = f.keep_id;

-- Everything that was folded into a surviving row goes away. The join repeats
-- the grouping rather than trusting the update above to have marked anything,
-- so the delete cannot outrun it.
WITH stackable(vnum) AS (
    VALUES (101), (103), (201)
),
folded AS (
    SELECT i.owner_char_id, i.vnum, min(i.id) AS keep_id
    FROM item_instances i
    JOIN stackable s ON s.vnum = i.vnum
    WHERE i.owner_char_id IS NOT NULL
    GROUP BY i.owner_char_id, i.vnum
    HAVING count(*) > 1
)
DELETE FROM item_instances d
USING folded f
WHERE d.owner_char_id = f.owner_char_id
  AND d.vnum = f.vnum
  AND d.id <> f.keep_id;
