-- Reminders for Lunaria. Apply by hand after migrations/004_batch_runs.sql
-- on the Supabase project. The bot does not run this file.
-- Do not edit 001-004, and do not touch the other bots' tables.

begin;

create table public.companion_reminders (
  id bigint generated always as identity primary key,
  discord_id text not null,
  channel_id text not null,
  guild_id text not null default '',
  body text not null,
  fire_at timestamptz not null,
  created_at timestamptz not null default now(),
  fired_at timestamptz
);

create index companion_reminders_due
  on public.companion_reminders (fire_at)
  where fired_at is null;

create index companion_reminders_user
  on public.companion_reminders (discord_id)
  where fired_at is null;

alter table public.companion_reminders enable row level security;

revoke all on public.companion_reminders from anon, authenticated;

revoke all on sequence public.companion_reminders_id_seq
  from anon, authenticated;

grant select, insert, update, delete on public.companion_reminders
  to service_role;

grant usage, select on sequence public.companion_reminders_id_seq
  to service_role;

notify pgrst, 'reload schema';

commit;
