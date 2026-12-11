-- Runtime settings for Lunaria. Apply by hand after 002_relationships.sql
-- on the Supabase project. The bot does not run this file.
-- Do not edit 001 or 002, and do not touch the other bots' tables.

begin;

create table public.companion_settings (
  key text primary key,
  value jsonb not null,
  updated_at timestamptz not null default now()
);

alter table public.companion_settings enable row level security;

revoke all on public.companion_settings from anon, authenticated;

grant select, insert, update, delete on public.companion_settings to service_role;

notify pgrst, 'reload schema';

commit;
