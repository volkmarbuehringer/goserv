-- Remove exact duplicate email rows, keeping the lowest id.
-- This project has no foreign keys referencing clients, so no related rows
-- need to be repointed. Review this policy before applying in another database.
BEGIN;

-- Block writers until the cleanup and constraint change commit so a
-- concurrent insert cannot reintroduce duplicates after the DELETE.
LOCK TABLE public.clients IN ACCESS EXCLUSIVE MODE;

WITH ranked AS (
    SELECT
        id,
        row_number() OVER (PARTITION BY email ORDER BY id) AS duplicate_rank
    FROM public.clients
)
DELETE FROM public.clients AS client
USING ranked
WHERE client.id = ranked.id
  AND ranked.duplicate_rank > 1;

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1
        FROM pg_constraint
        WHERE conrelid = 'public.clients'::regclass
          AND conname = 'clients_email_key'
    ) THEN
        ALTER TABLE public.clients
            ADD CONSTRAINT clients_email_key UNIQUE (email);
    END IF;
END
$$;

COMMIT;
