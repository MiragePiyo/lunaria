-- Liked and disliked reply examples for Lunaria.
-- Apply by hand on the Supabase project before merge.
-- The bot does not run this file. Do not edit 001-005, and do not touch the other bots' tables.
-- Embeddings are 384 dimensions from the gte-small Edge Function.

begin;

create extension if not exists vector with schema extensions;

create table public.companion_examples (
  id bigint generated always as identity primary key,
  message_id text not null unique,
  channel_id text not null,
  guild_id text not null default '',
  context jsonb not null default '[]'::jsonb,
  reply text not null,
  label text not null check (label in ('good', 'bad')),
  score int not null default 0 check (score >= 0),
  embedding extensions.vector(384),
  created_at timestamptz not null default now()
);

create index companion_examples_embedding
  on public.companion_examples
  using hnsw (embedding extensions.vector_cosine_ops);

alter table public.companion_examples enable row level security;

revoke all on public.companion_examples from anon, authenticated;

revoke all on sequence public.companion_examples_id_seq
  from anon, authenticated;

grant select, insert, update, delete on public.companion_examples
  to service_role;

grant usage, select on sequence public.companion_examples_id_seq
  to service_role;

-- Cosine match. Only good examples, only service_role.
create or replace function public.match_companion_examples(
  query_embedding extensions.vector(384),
  match_count int,
  min_similarity double precision
)
returns table (
  id bigint,
  context jsonb,
  reply text,
  similarity double precision
)
language sql
stable
security definer
set search_path = public, extensions
as $$
  select
    e.id,
    e.context,
    e.reply,
    (1 - (e.embedding <=> query_embedding))::double precision as similarity
  from public.companion_examples e
  where e.label = 'good'
    and e.embedding is not null
    and (1 - (e.embedding <=> query_embedding)) >= min_similarity
  order by e.embedding <=> query_embedding
  limit least(greatest(coalesce(match_count, 0), 0), 3);
$$;

-- Argument typmods are not part of the function identity. vector(384) is stored as vector.
revoke all on function public.match_companion_examples(extensions.vector, integer, double precision)
  from public, anon, authenticated;

grant execute on function public.match_companion_examples(extensions.vector, integer, double precision)
  to service_role;

notify pgrst, 'reload schema';

commit;
