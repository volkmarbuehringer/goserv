-- Normalize stored email addresses to lowercase and make uniqueness
-- case-insensitive. 001 removes exact duplicates and adds clients_email_key;
-- this migration collapses rows that differ only by case and prevents future
-- mixed-case writes.
--
-- The ACCESS EXCLUSIVE lock blocks readers and writers while this runs. Run
-- with the service stopped. Safe to rerun.
BEGIN;

LOCK TABLE public.clients IN ACCESS EXCLUSIVE MODE;

WITH ranked AS (
    SELECT
        id,
        row_number() OVER (PARTITION BY lower(email) ORDER BY id) AS duplicate_rank
    FROM public.clients
    WHERE email IS NOT NULL
)
DELETE FROM public.clients AS client
USING ranked
WHERE client.id = ranked.id
  AND ranked.duplicate_rank > 1;

UPDATE public.clients
SET email = lower(email)
WHERE email IS NOT NULL
  AND email <> lower(email);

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

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1
        FROM pg_constraint
        WHERE conrelid = 'public.clients'::regclass
          AND conname = 'clients_email_lowercase_check'
    ) THEN
        ALTER TABLE public.clients
            ADD CONSTRAINT clients_email_lowercase_check CHECK (email = lower(email));
    END IF;
END
$$;

COMMIT;
