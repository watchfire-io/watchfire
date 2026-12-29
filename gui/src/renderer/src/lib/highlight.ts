// v12 — syntax colours for diffs. The languages are the ones CodeMirror
// knows; each loads on first use.
import { useEffect, useState } from 'react'
import { LanguageDescription, type LanguageSupport } from '@codemirror/language'
import { languages } from '@codemirror/language-data'
import { classHighlighter, highlightCode } from '@lezer/highlight'
import { ADD, DEL } from './diff-rows'
import type { Hunk } from '../generated/watchfire_pb'

export interface Token {
  text: string
  cls: string
}

/** Tokens per hunk, per line. */
export type HighlightedHunks = Token[][][]

const MAX_LINES = 4000

function highlightLines(support: LanguageSupport, lines: string[]): Token[][] {
  const code = lines.join('\n')
  const out: Token[][] = [[]]
  highlightCode(
    code,
    support.language.parser.parse(code),
    classHighlighter,
    (text, cls) => out[out.length - 1].push({ text, cls }),
    () => out.push([])
  )
  return out
}

// The two sides are parsed apart: together they are not a program.
function highlightHunk(support: LanguageSupport, hunk: Hunk): Token[][] {
  const out: Token[][] = new Array(hunk.lines.length)
  for (const skip of [ADD, DEL]) {
    const index = hunk.lines.map((_, i) => i).filter((i) => (hunk.lines[i].kind as number) !== skip)
    const tokens = highlightLines(support, index.map((i) => hunk.lines[i].text))
    index.forEach((line, k) => (out[line] = tokens[k] ?? []))
  }
  return out
}

/** The file's tokens, or null while loading and for plain text. */
export function useHighlight(path: string, hunks: Hunk[], enabled: boolean): HighlightedHunks | null {
  const [tokens, setTokens] = useState<HighlightedHunks | null>(null)
  useEffect(() => {
    setTokens(null)
    if (!enabled || hunks.reduce((n, h) => n + h.lines.length, 0) > MAX_LINES) return
    const lang = LanguageDescription.matchFilename(languages, path.split('/').pop() ?? path)
    if (!lang) return
    let cancelled = false
    lang
      .load()
      .then((support) => {
        if (!cancelled) setTokens(hunks.map((h) => highlightHunk(support, h)))
      })
      .catch(() => {})
    return () => {
      cancelled = true
    }
  }, [path, hunks, enabled])
  return tokens
}
