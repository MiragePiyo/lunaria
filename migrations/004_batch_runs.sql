-- Nightly batch ledger for Lunaria. Apply by hand after 003_settings.sql
-- on the Supabase project. The bot does not run this file.
-- Do not edit 001, 002, or 003, and do not touch the other bots' tables
-- (profile, voice_sessions, pinned_messages, totp_services, chat_logs).

begin;

create table public.companion_batch_runs (
  id bigint generated always as identity primary key,
  kind text not null check (kind in ('summary', 'notes')),
  channel_id text not null default '',
  member_id text not null default '',
  on_date date not null,
  created_at timestamptz not null default now(),
  unique (kind, channel_id, member_id, on_date)
);

create index companion_batch_runs_date
  on public.companion_batch_runs (on_date desc);

alter table public.companion_batch_runs enable row level security;

revoke all on public.companion_batch_runs from anon, authenticated;

revoke all on sequence public.companion_batch_runs_id_seq
  from anon, authenticated;

grant select, insert, update, delete on public.companion_batch_runs
  to service_role;

grant usage, select on sequence public.companion_batch_runs_id_seq
  to service_role;

notify pgrst, 'reload schema';

commit;
