-- Lunaria tables for the existing Supabase project
--. Apply this file by hand in the SQL editor.
-- The bot does not run it.
--
-- Do not alter the other bots' tables: profile, voice_sessions, pinned_messages,
-- totp_services, chat_logs. This script only creates companion_* objects.

begin;

create extension if not exists pgroonga with schema extensions;

create table public.companion_members (
  discord_id text primary key,
  display_name text not null,
  updated_at timestamptz not null default now()
);

create table public.companion_memory_entries (
  id bigint generated always as identity primary key,
  scope text not null check (scope in ('shared', 'member')),
  member_id text references public.companion_members (discord_id),
  body text not null,
  source text not null
    check (source in ('human', 'auto', 'candidate_applied')),
  updated_at timestamptz not null default now(),
  constraint companion_memory_scope_chk check (
    (scope = 'shared' and member_id is null)
    or (scope = 'member' and member_id is not null)
  )
);

create index companion_memory_entries_pgroonga
  on public.companion_memory_entries using pgroonga (body);

create index companion_memory_entries_member
  on public.companion_memory_entries (member_id)
  where scope = 'member';

create table public.companion_daily_summaries (
  id bigint generated always as identity primary key,
  channel_id text not null,
  on_date date not null,
  body text not null,
  unique (channel_id, on_date)
);

create index companion_daily_summaries_pgroonga
  on public.companion_daily_summaries using pgroonga (body);

create table public.companion_memory_candidates (
  id bigint generated always as identity primary key,
  scope text not null check (scope in ('shared', 'member')),
  member_id text,
  action text not null check (action in ('add', 'update', 'delete')),
  target_id bigint references public.companion_memory_entries (id),
  body text,
  reason text not null,
  confidence real not null check (confidence between 0 and 1),
  status text not null
    check (status in ('pending', 'accepted', 'rejected', 'auto_applied')),
  created_at timestamptz not null default now(),
  reviewed_at timestamptz
);

create index companion_memory_candidates_pending
  on public.companion_memory_candidates (status, created_at)
  where status = 'pending';

create table public.companion_usage_logs (
  id bigint generated always as identity primary key,
  created_at timestamptz not null default now(),
  model text not null,
  kind text not null,
  prompt_tokens integer,
  cached_tokens integer,
  completion_tokens integer,
  allowance numeric,
  latency_ms integer,
  channel_id text
);

create index companion_usage_logs_created
  on public.companion_usage_logs (created_at desc);

-- Read by the search_history tool via PostgREST RPC.
-- Invoker rights: service_role bypasses RLS; anon does not get execute.
create or replace function public.companion_search_memory(q text, lim integer default 8)
returns table (
  kind text,
  id bigint,
  scope text,
  member_id text,
  channel_id text,
  on_date date,
  body text
)
language sql
stable
set search_path = public, extensions
as $$
  select hits.kind, hits.id, hits.scope, hits.member_id, hits.channel_id, hits.on_date, hits.body
  from (
    select 'memory'::text as kind,
           e.id,
           e.scope,
           e.member_id,
           null::text as channel_id,
           null::date as on_date,
           e.body
    from public.companion_memory_entries e
    where e.body &@~ q
    union all
    select 'summary'::text,
           s.id,
           null::text,
           null::text,
           s.channel_id,
           s.on_date,
           s.body
    from public.companion_daily_summaries s
    where s.body &@~ q
  ) as hits
  limit greatest(coalesce(lim, 8), 1);
$$;

alter table public.companion_members enable row level security;
alter table public.companion_memory_entries enable row level security;
alter table public.companion_daily_summaries enable row level security;
alter table public.companion_memory_candidates enable row level security;
alter table public.companion_usage_logs enable row level security;

revoke all on public.companion_members,
  public.companion_memory_entries,
  public.companion_daily_summaries,
  public.companion_memory_candidates,
  public.companion_usage_logs
  from anon, authenticated;

revoke all on sequence
  public.companion_memory_entries_id_seq,
  public.companion_daily_summaries_id_seq,
  public.companion_memory_candidates_id_seq,
  public.companion_usage_logs_id_seq
  from anon, authenticated;

grant select, insert, update, delete on public.companion_members,
  public.companion_memory_entries,
  public.companion_daily_summaries,
  public.companion_memory_candidates,
  public.companion_usage_logs
  to service_role;

grant usage, select on sequence
  public.companion_memory_entries_id_seq,
  public.companion_daily_summaries_id_seq,
  public.companion_memory_candidates_id_seq,
  public.companion_usage_logs_id_seq
  to service_role;

revoke all on function public.companion_search_memory(text, integer) from public, anon, authenticated;
grant execute on function public.companion_search_memory(text, integer) to service_role;

notify pgrst, 'reload schema';

commit;
