// Reads a scenario as JSON on stdin, runs it with MiniSearch (JavaScript) and
// prints the results as JSON. Used by compat_test.go.
import MiniSearch from 'minisearch'

const camel = (s) => s.replace(/_([a-z])/g, (_, c) => c.toUpperCase())

function searchOptions (opts = {}) {
  const out = {}
  for (const [key, value] of Object.entries(opts)) {
    if (key === 'queries') {
      out.queries = value.map(toQuery)
    } else if (key === 'prefix' && value === 'last') {
      out.prefix = (term, i, terms) => i === terms.length - 1
    } else if (key === 'boost_document_field') {
      out.boostDocument = (id, term, stored) => stored ? stored[value] : 1
    } else if (key === 'filter_eq') {
      out.filter = (result) => result[value[0]] === value[1]
    } else {
      out[camel(key)] = value
    }
  }
  return out
}

function toQuery (q) {
  if (q === '*WILDCARD*') return MiniSearch.wildcard
  if (typeof q === 'string') return q
  return searchOptions(q)
}

const input = JSON.parse(await new Promise((resolve) => {
  let data = ''
  process.stdin.on('data', (chunk) => { data += chunk })
  process.stdin.on('end', () => resolve(data))
}))

const options = { autoVacuum: false, ...searchOptions(input.options) }
let ms
if (input.index_json) {
  ms = MiniSearch.loadJSON(input.index_json, options)
} else {
  ms = new MiniSearch(options)
}

for (const op of input.operations || []) {
  if (op.op === 'add_all') ms.addAll(op.documents)
  else if (op.op === 'remove') ms.remove(op.document)
  else if (op.op === 'discard') ms.discard(op.id)
  else if (op.op === 'replace') ms.replace(op.document)
  else if (op.op === 'vacuum') await ms.vacuum()
}

const results = (input.queries || []).map(({ query, options }) =>
  ms.search(toQuery(query), searchOptions(options)).map((r) => ({
    id: r.id, score: r.score, terms: r.terms, query_terms: r.queryTerms, match: r.match
  })))
const suggestions = (input.suggestions || []).map(({ query, options }) =>
  ms.autoSuggest(query, searchOptions(options)))
const tokens = (input.tokenize || []).map((text) => MiniSearch.getDefault('tokenize')(text))
const lowered = (input.lowercase || []).map((text) => text.toLowerCase())
const numbers = (input.numbers || []).map((n) => String(n))

process.stdout.write(JSON.stringify({
  index_json: JSON.stringify(ms),
  document_count: ms.documentCount,
  term_count: ms.termCount,
  results,
  suggestions,
  tokens,
  lowered,
  numbers
}))
