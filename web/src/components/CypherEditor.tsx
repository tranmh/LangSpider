import { defaultKeymap, history, historyKeymap } from "@codemirror/commands";
import { bracketMatching, HighlightStyle, StreamLanguage, syntaxHighlighting } from "@codemirror/language";
import { EditorState, Prec, StateEffect, StateField } from "@codemirror/state";
import { Decoration, drawSelection, EditorView, keymap, lineNumbers, placeholder, type DecorationSet } from "@codemirror/view";
import { tags } from "@lezer/highlight";
import { useEffect, useRef } from "react";

const KEYWORDS =
  /^(all|and|any|as|asc|ascending|by|call|case|contains|count|desc|descending|distinct|else|end|ends|exists|false|in|is|limit|match|none|not|null|offset|on|optional|or|order|return|shortest|single|skip|starts|then|true|union|unwind|when|where|with|xor|yield)$/i;

type State = { block: boolean; afterColon: boolean; labelled: boolean };

/** CodeMirror's own mode for Cypher knows neither labels nor escapes nor block comments. */
const cypher = StreamLanguage.define<State>({
  startState: () => ({ block: false, afterColon: false, labelled: false }),
  copyState: (s) => ({ ...s }),
  token(stream, state) {
    if (state.block) {
      if (stream.skipTo("*/")) {
        stream.match("*/");
        state.block = false;
      } else stream.skipToEnd();
      return "comment";
    }
    if (stream.eatSpace()) return null;
    if (stream.match("//")) {
      stream.skipToEnd();
      return "comment";
    }
    if (stream.match("/*")) {
      state.block = true;
      return "comment";
    }
    if (stream.match(/^'(\\.|[^'\\])*'?/) || stream.match(/^"(\\.|[^"\\])*"?/)) return "string";
    const label = state.afterColon;
    if (stream.match(/^\$\w+/)) return "atom";
    if (stream.match(/^\d+(\.\d+)?/)) return "number";
    const word = stream.match(/^(`[^`]*`?|[A-Za-z_]\w*)/) as RegExpMatchArray | null;
    if (word) {
      state.afterColon = false;
      state.labelled = label;
      if (label) return "typeName";
      if (KEYWORDS.test(word[0])) return "keyword";
      return stream.match(/^(\.\w+)*\(/, false) ? "function" : "variableName";
    }
    const c = stream.next();
    // In {name: 1} a colon does not start a label, but there it follows a name and precedes a space.
    if (c === ":") state.afterColon = !/\s/.test(stream.peek() ?? " ");
    else if (c === "|" || c === "&") state.afterColon = state.labelled; // as in :EXTENDS|IMPLEMENTS
    else if (c !== "!") state.afterColon = false;
    return "operator";
  },
  languageData: { commentTokens: { line: "//", block: { open: "/*", close: "*/" } }, closeBrackets: { brackets: ["(", "[", "{", "'", '"', "`"] } },
  tokenTable: { function: tags.function(tags.variableName) },
});

const colors = HighlightStyle.define([
  { tag: tags.keyword, color: "var(--code-keyword)", fontWeight: "600" },
  { tag: tags.typeName, color: "var(--code-label)" },
  { tag: tags.string, color: "var(--code-string)" },
  { tag: [tags.number, tags.atom], color: "var(--code-value)" },
  { tag: tags.function(tags.variableName), color: "var(--code-function)" },
  { tag: tags.comment, color: "var(--ink-3)", fontStyle: "italic" },
]);

const setError = StateEffect.define<number | undefined>();

/** Underlines the word where the database stopped to understand, until the text changes. */
const errorMark = StateField.define<DecorationSet>({
  create: () => Decoration.none,
  update(marks, tr) {
    if (tr.docChanged) marks = Decoration.none;
    for (const e of tr.effects) {
      if (!e.is(setError)) continue;
      if (e.value === undefined) return Decoration.none;
      const line = tr.state.doc.lineAt(Math.min(e.value, tr.state.doc.length));
      const rest = line.text.slice(e.value - line.from);
      const length = Math.max(1, /^\w*/.exec(rest)![0].length);
      const from = Math.min(e.value, Math.max(line.from, line.to - 1));
      const mark = Decoration.line({ class: "cm-error-line" }).range(line.from);
      marks = from < line.to ? Decoration.set([mark, Decoration.mark({ class: "cm-error" }).range(from, Math.min(line.to, from + length))]) : Decoration.set([mark]);
    }
    return marks;
  },
  provide: (f) => EditorView.decorations.from(f),
});

type Props = {
  value: string;
  /** One-based, as the server gives it. */
  error: { line: number; column: number } | undefined;
  onChange: (value: string) => void;
  onRun: () => void;
};

export function CypherEditor({ value, error, onChange, onRun }: Props) {
  const box = useRef<HTMLDivElement>(null);
  const view = useRef<EditorView>(null);
  const handlers = useRef({ onChange, onRun });
  handlers.current = { onChange, onRun };

  useEffect(() => {
    const run = () => {
      handlers.current.onRun();
      return true;
    };
    const editor = new EditorView({
      parent: box.current!,
      state: EditorState.create({
        doc: value,
        extensions: [
          Prec.highest(keymap.of([{ key: "Mod-Enter", run }])),
          keymap.of([
            ...defaultKeymap,
            ...historyKeymap,
          ]),
          history(),
          lineNumbers(),
          drawSelection(),
          bracketMatching(),
          cypher,
          syntaxHighlighting(colors),
          errorMark,
          placeholder("MATCH (f:File {repo: $repo}) RETURN f LIMIT 25"),
          EditorView.lineWrapping,
          EditorView.contentAttributes.of({ "aria-label": "Cypher query" }),
          EditorView.updateListener.of((u) => u.docChanged && handlers.current.onChange(u.state.doc.toString())),
        ],
      }),
    });
    view.current = editor;
    return () => editor.destroy();
  }, []);

  useEffect(() => {
    const editor = view.current!;
    const doc = editor.state.doc;
    if (doc.toString() !== value) {
      editor.dispatch({ changes: { from: 0, to: doc.length, insert: value }, selection: { anchor: value.length } });
      editor.focus();
    }
  }, [value]);

  useEffect(() => {
    const doc = view.current!.state.doc;
    const at = error && error.line <= doc.lines ? doc.line(error.line).from + error.column - 1 : undefined;
    view.current!.dispatch({ effects: setError.of(at), ...(at !== undefined && { selection: { anchor: Math.min(at, doc.length) }, scrollIntoView: true }) });
  }, [error]);

  return <div className="editor" ref={box} />;
}
