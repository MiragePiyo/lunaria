-- Relationship scores for Lunaria. Apply by hand after 001_companion.sql.
-- The bot does not run this file. Do not edit 001, and do not touch the other bots' tables.

begin;

create table public.companion_relationships (
  discord_id text primary key references public.companion_members (discord_id),
  affinity integer not null default 0 check (affinity between -100 and 100),
  trust integer not null default 0 check (trust between 0 and 100),
  exasperation integer not null default 0 check (exasperation between 0 and 100),
  aversion integer not null default 0 check (aversion between 0 and 100),
  impression text not null default '',
  nickname text not null default '',
  address text not null default '',
  updated_at timestamptz not null default now()
);

create table public.companion_relationship_events (
  id bigint generated always as identity primary key,
  discord_id text not null references public.companion_members (discord_id),
  affinity_delta integer not null default 0,
  trust_delta integer not null default 0,
  exasperation_delta integer not null default 0,
  aversion_delta integer not null default 0,
  affinity integer not null,
  trust integer not null,
  exasperation integer not null,
  aversion integer not null,
  reason text not null,
  source text not null check (source in ('model', 'admin', 'nightly')),
  created_at timestamptz not null default now()
);

create index companion_relationship_events_member
  on public.companion_relationship_events (discord_id, created_at desc);

alter table public.companion_relationships enable row level security;
alter table public.companion_relationship_events enable row level security;

revoke all on public.companion_relationships,
  public.companion_relationship_events
  from anon, authenticated;

revoke all on sequence public.companion_relationship_events_id_seq
  from anon, authenticated;

grant select, insert, update, delete on public.companion_relationships,
  public.companion_relationship_events
  to service_role;

grant usage, select on sequence public.companion_relationship_events_id_seq
  to service_role;

notify pgrst, 'reload schema';

commit;
