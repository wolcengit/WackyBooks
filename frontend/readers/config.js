import { createHighlighterCore } from 'shiki/core';
import { createOnigurumaEngine } from 'shiki/engine/oniguruma';
import { parseAllDocuments } from 'yaml';
import { parse as parseToml } from 'smol-toml';

const grammars = {
  json: () => import('@shikijs/langs/json'),
  jsonl: () => import('@shikijs/langs/jsonl'),
  yaml: () => import('@shikijs/langs/yaml'),
  toml: () => import('@shikijs/langs/toml'),
  ini: () => import('@shikijs/langs/ini'),
  properties: () => import('@shikijs/langs/properties'),
  java: () => import('@shikijs/langs/java'),
  c: () => import('@shikijs/langs/c'),
  cpp: () => import('@shikijs/langs/cpp'),
  csharp: () => import('@shikijs/langs/csharp'),
  go: () => import('@shikijs/langs/go'),
  python: () => import('@shikijs/langs/python'),
  javascript: () => import('@shikijs/langs/javascript'),
  jsx: () => import('@shikijs/langs/jsx'),
  typescript: () => import('@shikijs/langs/typescript'),
  tsx: () => import('@shikijs/langs/tsx'),
  rust: () => import('@shikijs/langs/rust'),
  shellscript: () => import('@shikijs/langs/shellscript'),
  sql: () => import('@shikijs/langs/sql'),
  html: () => import('@shikijs/langs/html'),
  css: () => import('@shikijs/langs/css'),
};

const aliases = {
  h: 'c', cc: 'cpp', cxx: 'cpp', hpp: 'cpp', hh: 'cpp', hxx: 'cpp',
  cs: 'csharp', py: 'python', pyi: 'python', js: 'javascript', mjs: 'javascript',
  cjs: 'javascript', ts: 'typescript', mts: 'typescript', cts: 'typescript',
  rs: 'rust', sh: 'shellscript', bash: 'shellscript', zsh: 'shellscript', htm: 'html',
};

const invalidSyntax = {
  tokens(lines) {
    const invalid = lines.some(line => line.some(token => token.explanation?.some(part =>
      part.scopes.some(({ scopeName }) => scopeName.startsWith('invalid.illegal')))));
    if (invalid) throw new Error('Invalid syntax');
  },
};

let highlighter;
export async function highlight(text, lang) {
  if (text.length > 2 * 1024 * 1024) return '';
  lang = Object.hasOwn(aliases, lang) ? aliases[lang] : lang;
  if (!Object.hasOwn(grammars, lang)) return '';
  if (lang === 'json') JSON.parse(text);
  if (lang === 'jsonl') {
    for (const line of text.split(/\r?\n/)) if (line.trim()) JSON.parse(line);
  }
  if (lang === 'yaml' && parseAllDocuments(text).some(doc => doc.errors.length)) throw new Error('Invalid YAML');
  if (lang === 'toml') parseToml(text);
  if (lang === 'ini' && text.split(/\r?\n/).some(line => /^\s*\[/.test(line) && !/^\s*\[[^\]]+\]\s*(?:[;#].*)?$/.test(line))) {
    throw new Error('Invalid INI section');
  }
  if (lang === 'properties') {
    for (const line of text.split(/\r?\n/)) {
      if (/^\s*[#!]/.test(line)) continue;
      if (/(?<!\\)(?:\\\\)*\\u(?![0-9a-fA-F]{4})/.test(line)) throw new Error('Invalid properties escape');
    }
  }
  highlighter ??= createHighlighterCore({
    engine: createOnigurumaEngine(import('shiki/wasm')),
    themes: [import('@shikijs/themes/github-light')],
    langs: [],
  });
  const renderer = await highlighter;
  if (!renderer.getLoadedLanguages().includes(lang)) await renderer.loadLanguage(grammars[lang]());
  return renderer.codeToHtml(text, {
    lang, theme: 'github-light', includeExplanation: 'scopeName', transformers: [invalidSyntax],
  });
}
