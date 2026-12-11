import 'jsr:@supabase/functions-js/edge-runtime.d.ts'

// gte-small is built into the Edge Runtime. It is 384 dimensions.
// Deploy with verify_jwt = true. The bot calls this with the service role key.
const session = new Supabase.ai.Session('gte-small')

Deno.serve(async (req) => {
  if (req.method !== 'POST') {
    return new Response(JSON.stringify({ error: 'POST only' }), { status: 405 })
  }
  const auth = req.headers.get('Authorization') ?? ''
  if (!auth.startsWith('Bearer ')) {
    return new Response(JSON.stringify({ error: 'unauthorized' }), { status: 401 })
  }
  let input = ''
  try {
    const body = await req.json()
    input = typeof body?.input === 'string' ? body.input.trim() : ''
  } catch {
    return new Response(JSON.stringify({ error: 'json' }), { status: 400 })
  }
  if (!input) {
    return new Response(JSON.stringify({ error: 'input' }), { status: 400 })
  }
  const embedding = await session.run(input, {
    mean_pool: true,
    normalize: true,
  })
  return new Response(JSON.stringify({ embedding }), {
    headers: { 'Content-Type': 'application/json' },
  })
})
