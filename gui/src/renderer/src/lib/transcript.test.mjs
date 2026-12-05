// Session transcript model (v11): rendered transcript text → chat turns.

import { describe, test } from 'node:test'
import assert from 'node:assert/strict'
import { isTranscript, markdownBlocks, parseTranscript } from './transcript.ts'

const SAMPLE = `## User

check the last release

## Assistant

[Tool: Bash]

## Assistant

[Tool: Bash]

## Assistant

[Tool: Read]

## Assistant

The latest release is **v3.12.0**.

It has no open issues.

## User

align it
`

describe('transcript', () => {
  test('a raw terminal capture is not a transcript', () => {
    assert.equal(isTranscript(SAMPLE), true)
    assert.equal(isTranscript('Claude Code v2.1\n[>0q\nbypass permissions on'), false)
  })

  test('sections of one speaker merge into a turn; tool runs collapse', () => {
    const turns = parseTranscript(SAMPLE)
    assert.deepEqual(turns.map((t) => t.role), ['user', 'assistant', 'user'])
    assert.deepEqual(turns[0].parts, [{ kind: 'text', text: 'check the last release' }])
    assert.deepEqual(turns[1].parts, [
      { kind: 'tools', tools: [{ name: 'Bash', count: 2 }, { name: 'Read', count: 1 }], total: 3 },
      { kind: 'text', text: 'The latest release is **v3.12.0**.\n\nIt has no open issues.' }
    ])
    assert.deepEqual(turns[2].parts, [{ kind: 'text', text: 'align it' }])
  })

  test('text between tool calls keeps its place', () => {
    const turns = parseTranscript('## Assistant\n\nLooking.\n\n[Tool: Grep]\n\n## Assistant\n\nFound it.\n\n[Tool: Edit]\n')
    assert.deepEqual(turns[0].parts.map((p) => p.kind), ['text', 'tools', 'text', 'tools'])
  })

  test('a role heading or tool line inside a code fence is content', () => {
    const turns = parseTranscript('## Assistant\n\n```md\n## User\n[Tool: Bash]\n```\n')
    assert.equal(turns.length, 1)
    assert.deepEqual(turns[0].parts, [{ kind: 'text', text: '```md\n## User\n[Tool: Bash]\n```' }])
  })

  test('an assistant heading that is not a role stays in the message', () => {
    const turns = parseTranscript('## Assistant\n\n## Summary\n\nDone.\n')
    assert.equal(turns.length, 1)
    assert.equal(turns[0].parts[0].text, '## Summary\n\nDone.')
  })

  test('markdown blocks: headings, lists, code, tables, paragraphs', () => {
    const blocks = markdownBlocks(
      '## Plan\nFirst line\nsecond line\n\n- one\n- two\n  wrapped\n\n1. a\n2. b\n\n```go\nx := 1\n\ny := 2\n```\n| a | b |\n|---|---|\n| 1 | 2 |\nafter'
    )
    assert.deepEqual(blocks, [
      { kind: 'heading', level: 2, text: 'Plan' },
      { kind: 'paragraph', text: 'First line\nsecond line' },
      { kind: 'list', ordered: false, items: ['one', 'two\nwrapped'] },
      { kind: 'list', ordered: true, items: ['a', 'b'] },
      { kind: 'code', lang: 'go', text: 'x := 1\n\ny := 2' },
      { kind: 'table', text: '| a | b |\n|---|---|\n| 1 | 2 |' },
      { kind: 'paragraph', text: 'after' }
    ])
  })

  test('an unclosed code fence keeps the rest as code', () => {
    assert.deepEqual(markdownBlocks('```\nleft open'), [{ kind: 'code', lang: '', text: 'left open' }])
  })
})
