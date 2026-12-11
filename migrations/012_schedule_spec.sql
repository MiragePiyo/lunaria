-- 012: deterministic schedule specs. Apply by hand before merge.
-- Idempotent. Adds the spec column only; existing rows of a deployment are converted by hand.
-- Does not delete rows. Other bots' tables are out of scope.

begin;

alter table public.companion_schedules
  add column if not exists spec jsonb not null default '{}'::jsonb;

notify pgrst, 'reload schema';

commit;
