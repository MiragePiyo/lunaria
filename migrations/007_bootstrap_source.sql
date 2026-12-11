-- Allow one-off profile bootstrap notes.
-- Apply by hand on the Supabase project before --apply.
-- The bot does not run this file. It does not delete or rewrite existing notes.
-- Do not touch the other bots' tables.
-- A text search of the check definition never sees the words written here,
-- because Postgres stores a column check as "= ANY (ARRAY[...])".
-- The column check is named companion_memory_entries_source_check.
-- Drop that name if it is already there, then add it again. Safe to re-run.

begin;

alter table public.companion_memory_entries
  drop constraint if exists companion_memory_entries_source_check;

alter table public.companion_memory_entries
  add constraint companion_memory_entries_source_check
  check (source in ('human', 'auto', 'candidate_applied', 'bootstrap'));

notify pgrst, 'reload schema';

commit;
