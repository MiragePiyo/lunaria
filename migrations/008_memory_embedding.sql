-- Embeddings for member notes, so a reply can pull a few related memories.
-- Apply by hand on the Supabase project. The bot does not run this file.
-- Safe to re-run. It does not delete or rewrite note text.
-- Do not touch the other bots' tables.
-- Vectors are 384 dimensions from the gte-small Edge Function lunaria-embed.
-- Existing rows stay with a null embedding until the bot backfills them.

begin;

create extension if not exists vector with schema extensions;

alter table public.companion_memory_entries
  add column if not exists embedding extensions.vector(384);

create index if not exists companion_memory_entries_embedding
  on public.companion_memory_entries
  using hnsw (embedding extensions.vector_cosine_ops);

create or replace function public.match_companion_memory(
  query_embedding extensions.vector(384),
  match_count int,
  min_similarity double precision,
  exclude_ids text[]
)
returns table (
  member_id text,
  display_name text,
  body text,
  similarity double precision
)
language sql
stable
security definer
set search_path = public, extensions
as $$
  select
    e.member_id,
    m.display_name,
    e.body,
    (1 - (e.embedding <=> query_embedding))::double precision as similarity
  from public.companion_memory_entries e
  left join public.companion_members m on m.discord_id = e.member_id
  where e.scope = 'member'
    and e.embedding is not null
    and not (e.member_id = any(coalesce(exclude_ids, '{}')))
    and (1 - (e.embedding <=> query_embedding)) >= min_similarity
  order by e.embedding <=> query_embedding
  limit least(greatest(coalesce(match_count, 0), 0), 3);
$$;

revoke all on function public.match_companion_memory(extensions.vector, integer, double precision, text[])
  from public, anon, authenticated;

grant execute on function public.match_companion_memory(extensions.vector, integer, double precision, text[])
  to service_role;

notify pgrst, 'reload schema';

commit;
