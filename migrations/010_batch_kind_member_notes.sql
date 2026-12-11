-- Allow kind member_notes on the nightly batch ledger.
-- Already applied on the Supabase project as lunaria_010_batch_kind_member_notes.
-- The bot does not run this file. Do not touch the other bots' tables.

begin;

alter table public.companion_batch_runs drop constraint companion_batch_runs_kind_check;
alter table public.companion_batch_runs
  add constraint companion_batch_runs_kind_check
  check (kind = any (array['summary'::text, 'notes'::text, 'member_notes'::text]));

notify pgrst, 'reload schema';

commit;
