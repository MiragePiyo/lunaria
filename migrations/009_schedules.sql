-- One-shot and cron schedules. Apply by hand on the Supabase project.
-- The bot does not run this file. It does not delete rows.
-- Do not touch the other bots' tables.

begin;

create table if not exists public.companion_schedules (
  id bigint generated always as identity primary key,
  channel_id text not null,
  guild_id text not null default '',
  member_id text not null default '',
  prompt text not null,
  mention_id text not null default '',
  cron text not null default '',
  timezone text not null default 'Asia/Tokyo',
  run_at timestamptz,
  next_run_at timestamptz not null,
  last_run_at timestamptz,
  enabled boolean not null default true,
  source text not null default 'human',
  check_kind text not null default '',
  check_args jsonb not null default '{}'::jsonb,
  created_at timestamptz not null default now(),
  constraint companion_schedules_source_check check (source in ('human', 'member', 'system')),
  constraint companion_schedules_when_check check (cron <> '' or run_at is not null)
);

create index if not exists companion_schedules_due
  on public.companion_schedules (next_run_at)
  where enabled;

create index if not exists companion_schedules_member
  on public.companion_schedules (member_id)
  where enabled;

create unique index if not exists companion_schedules_one_system_check
  on public.companion_schedules (check_kind)
  where source = 'system' and check_kind <> '';

alter table public.companion_schedules enable row level security;

revoke all on public.companion_schedules from anon, authenticated;

grant select, insert, update, delete on public.companion_schedules to service_role;

grant usage, select on sequence public.companion_schedules_id_seq to service_role;

notify pgrst, 'reload schema';

commit;
