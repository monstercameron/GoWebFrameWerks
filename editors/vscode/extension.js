'use strict';

const vscode = require('vscode');
const cp = require('child_process');
const fs = require('fs');
const path = require('path');

const VARIANTS = [
  { label: 'sm:', detail: 'Responsive @media (min-width: 640px)' },
  { label: 'md:', detail: 'Responsive @media (min-width: 768px)' },
  { label: 'lg:', detail: 'Responsive @media (min-width: 1024px)' },
  { label: 'xl:', detail: 'Responsive @media (min-width: 1280px)' },
  { label: '2xl:', detail: 'Responsive @media (min-width: 1536px)' },
  { label: 'hover:', detail: 'Pseudo-class :hover' },
  { label: 'focus:', detail: 'Pseudo-class :focus' },
  { label: 'focus-visible:', detail: 'Pseudo-class :focus-visible' },
  { label: 'focus-within:', detail: 'Pseudo-class :focus-within' },
  { label: 'active:', detail: 'Pseudo-class :active' },
  { label: 'disabled:', detail: 'Pseudo-class :disabled' },
  { label: 'dark:', detail: 'Color-scheme dark variant' },
  { label: 'motion-reduce:', detail: 'Media prefers-reduced-motion: reduce' },
  { label: 'aria-expanded:', detail: 'ARIA state [aria-expanded="true"]' },
  { label: 'aria-selected:', detail: 'ARIA state [aria-selected="true"]' },
  { label: 'aria-disabled:', detail: 'ARIA state [aria-disabled="true"]' },
  { label: 'aria-checked:', detail: 'ARIA state [aria-checked="true"]' },
  { label: 'aria-current:', detail: 'ARIA state [aria-current="page"]' },
  { label: 'aria-pressed:', detail: 'ARIA state [aria-pressed="true"]' },
  { label: 'aria-busy:', detail: 'ARIA state [aria-busy="true"]' },
  { label: 'aria-hidden:', detail: 'ARIA state [aria-hidden="true"]' },
  { label: 'aria-readonly:', detail: 'ARIA state [aria-readonly="true"]' },
  { label: 'aria-required:', detail: 'ARIA state [aria-required="true"]' },
  { label: 'aria-invalid:', detail: 'ARIA state [aria-invalid="true"]' },
  { label: 'aria-[...]:', insertText: 'aria-[${1:attr=value}]:', detail: 'Arbitrary ARIA attribute selector', snippet: true }
];

const STATIC_UTILITIES = [
  // Display & Layout
  'block', 'inline-block', 'inline', 'flex', 'inline-flex', 'grid', 'inline-grid', 'hidden', 'container',
  'box-border', 'box-content',
  // Flexbox & Grid
  'flex-row', 'flex-row-reverse', 'flex-col', 'flex-col-reverse', 'flex-wrap', 'flex-wrap-reverse', 'flex-nowrap',
  'flex-1', 'flex-auto', 'flex-initial', 'flex-none', 'grow', 'grow-0', 'shrink', 'shrink-0',
  'items-start', 'items-center', 'items-end', 'items-stretch', 'items-baseline',
  'justify-start', 'justify-center', 'justify-end', 'justify-between', 'justify-around', 'justify-evenly',
  'self-auto', 'self-start', 'self-center', 'self-end', 'self-stretch',
  'grid-cols-1', 'grid-cols-2', 'grid-cols-3', 'grid-cols-4', 'grid-cols-5', 'grid-cols-6',
  'grid-cols-7', 'grid-cols-8', 'grid-cols-9', 'grid-cols-10', 'grid-cols-11', 'grid-cols-12', 'grid-cols-none',
  'grid-rows-1', 'grid-rows-2', 'grid-rows-3', 'grid-rows-4', 'grid-rows-6', 'grid-rows-none',
  'col-auto', 'col-span-full', 'col-span-1', 'col-span-2', 'col-span-3', 'col-span-4', 'col-span-6', 'col-span-12',
  // Positioning, Z-index & Overflow
  'static', 'relative', 'absolute', 'fixed', 'sticky',
  'inset-0', 'inset-x-0', 'inset-y-0', 'top-0', 'right-0', 'bottom-0', 'left-0',
  'z-0', 'z-10', 'z-20', 'z-30', 'z-40', 'z-50', 'z-auto',
  'overflow-auto', 'overflow-hidden', 'overflow-scroll', 'overflow-visible', 'overflow-clip',
  'overflow-x-auto', 'overflow-x-hidden', 'overflow-x-scroll',
  'overflow-y-auto', 'overflow-y-hidden', 'overflow-y-scroll',
  // Spacing & Sizing
  'p-0', 'p-1', 'p-2', 'p-3', 'p-4', 'p-5', 'p-6', 'p-8', 'p-10', 'p-12',
  'px-0', 'px-1', 'px-2', 'px-3', 'px-4', 'px-5', 'px-6', 'px-8',
  'py-0', 'py-1', 'py-2', 'py-3', 'py-4', 'py-5', 'py-6',
  'pt-0', 'pt-2', 'pt-4', 'pr-0', 'pr-2', 'pr-4', 'pb-0', 'pb-2', 'pb-4', 'pl-0', 'pl-2', 'pl-4',
  'm-0', 'm-1', 'm-2', 'm-3', 'm-4', 'm-6', 'm-8', 'm-auto',
  'mx-0', 'mx-2', 'mx-4', 'mx-auto', 'my-0', 'my-2', 'my-4', 'my-auto',
  'mt-0', 'mt-1', 'mt-2', 'mt-4', 'mt-6', 'mr-0', 'mr-2', 'mr-4', 'mb-0', 'mb-2', 'mb-4', 'ml-0', 'ml-2', 'ml-4',
  'gap-0', 'gap-1', 'gap-2', 'gap-3', 'gap-4', 'gap-5', 'gap-6', 'gap-8', 'gap-x-2', 'gap-x-4', 'gap-y-2', 'gap-y-4',
  'w-auto', 'w-full', 'w-screen', 'w-min', 'w-max', 'w-fit', 'w-1/2', 'w-1/3', 'w-2/3', 'w-1/4', 'w-3/4',
  'w-4', 'w-6', 'w-8', 'w-10', 'w-12', 'w-16', 'w-24', 'w-32', 'w-48', 'w-64',
  'h-auto', 'h-full', 'h-screen', 'h-min', 'h-max', 'h-fit', 'h-4', 'h-6', 'h-8', 'h-10', 'h-12', 'h-16',
  'size-4', 'size-5', 'size-6', 'size-8', 'size-10', 'size-full',
  'min-w-0', 'min-w-full', 'min-h-0', 'min-h-full', 'min-h-screen',
  'max-w-xs', 'max-w-sm', 'max-w-md', 'max-w-lg', 'max-w-xl', 'max-w-2xl', 'max-w-3xl',
  'max-w-4xl', 'max-w-5xl', 'max-w-6xl', 'max-w-7xl', 'max-w-full', 'max-w-prose',
  'max-w-screen-sm', 'max-w-screen-md', 'max-w-screen-lg', 'max-w-screen-xl', 'max-w-screen-2xl',
  'max-h-full', 'max-h-screen',
  // Typography
  'text-xs', 'text-sm', 'text-base', 'text-lg', 'text-xl', 'text-2xl', 'text-3xl', 'text-4xl', 'text-5xl',
  'text-left', 'text-center', 'text-right', 'text-justify', 'text-start', 'text-end',
  'font-thin', 'font-extralight', 'font-light', 'font-normal', 'font-medium', 'font-semibold', 'font-bold', 'font-extrabold', 'font-black',
  'font-sans', 'font-serif', 'font-mono',
  'italic', 'not-italic', 'underline', 'overline', 'line-through', 'no-underline',
  'uppercase', 'lowercase', 'capitalize', 'normal-case', 'truncate', 'antialiased',
  'leading-none', 'leading-tight', 'leading-snug', 'leading-normal', 'leading-relaxed', 'leading-loose',
  'tracking-tighter', 'tracking-tight', 'tracking-normal', 'tracking-wide', 'tracking-wider', 'tracking-widest',
  'whitespace-normal', 'whitespace-nowrap', 'whitespace-pre', 'whitespace-pre-line', 'whitespace-pre-wrap', 'whitespace-break-spaces',
  'break-normal', 'break-words', 'break-all',
  'list-none', 'list-disc', 'list-decimal',
  // Gradients
  'bg-none',
  'bg-gradient-to-t', 'bg-gradient-to-tr', 'bg-gradient-to-r', 'bg-gradient-to-br',
  'bg-gradient-to-b', 'bg-gradient-to-bl', 'bg-gradient-to-l', 'bg-gradient-to-tl',
  'via-none',
  // Borders, Radius, Ring, Shadow, Outline
  'border', 'border-0', 'border-2', 'border-4', 'border-8',
  'border-t', 'border-r', 'border-b', 'border-l',
  'border-t-0', 'border-r-0', 'border-b-0', 'border-l-0',
  'border-t-2', 'border-r-2', 'border-b-2', 'border-l-2',
  'border-solid', 'border-dashed', 'border-dotted', 'border-double', 'border-none',
  'rounded', 'rounded-none', 'rounded-sm', 'rounded-md', 'rounded-lg', 'rounded-xl', 'rounded-2xl', 'rounded-3xl', 'rounded-full',
  'ring', 'ring-0', 'ring-1', 'ring-2', 'ring-4', 'ring-8', 'ring-inset',
  'shadow', 'shadow-none', 'shadow-sm', 'shadow-md', 'shadow-lg', 'shadow-xl', 'shadow-2xl', 'shadow-inner',
  'outline', 'outline-none',
  // Opacity, Interactivity, Transitions & Accessibility
  'opacity-0', 'opacity-25', 'opacity-50', 'opacity-75', 'opacity-80', 'opacity-90', 'opacity-100',
  'cursor-pointer', 'cursor-not-allowed', 'cursor-auto', 'cursor-default', 'cursor-wait', 'cursor-text', 'cursor-move', 'cursor-grab', 'cursor-grabbing',
  'select-none', 'select-text', 'select-all', 'select-auto',
  'pointer-events-none', 'pointer-events-auto',
  'transition', 'transition-none', 'transition-all', 'transition-colors', 'transition-opacity', 'transition-shadow', 'transition-transform',
  'duration-75', 'duration-100', 'duration-150', 'duration-200', 'duration-300', 'duration-500', 'duration-700',
  'ease-linear', 'ease-in', 'ease-out', 'ease-in-out',
  'sr-only', 'not-sr-only'
];

const COLOR_FAMILIES = [
  'slate', 'gray', 'zinc', 'neutral', 'stone',
  'red', 'orange', 'amber', 'yellow', 'lime', 'green', 'emerald', 'teal',
  'cyan', 'sky', 'blue', 'indigo', 'violet', 'purple', 'fuchsia', 'pink', 'rose'
];

const COLOR_SHADES = ['50', '100', '200', '300', '400', '500', '600', '700', '800', '900', '950'];
const SPECIAL_COLORS = ['white', 'black', 'transparent', 'current'];
const COLOR_PREFIXES = ['bg-', 'text-', 'border-', 'ring-', 'from-', 'via-', 'to-'];
const FEATURED_SHADES = ['50', '100', '200', '400', '500', '600', '700', '800', '900', '950'];

function buildAllColors() {
  const out = [...SPECIAL_COLORS];
  for (const fam of COLOR_FAMILIES) {
    for (const shade of COLOR_SHADES) {
      out.push(`${fam}-${shade}`);
    }
  }
  return out;
}

const ALL_COLORS = buildAllColors();

/**
 * Detects whether the cursor is inside a string literal passed to tw.Class(...)
 * or tw.ClassWhen(..., "..."), returning the active token and replacement range.
 */
function findTwClassContext(document, position) {
  const startLine = Math.max(0, position.line - 12);
  const range = new vscode.Range(new vscode.Position(startLine, 0), position);
  const text = document.getText(range);

  // Scan forward through the slice to track string/call state accurately.
  let inString = null; // '"' | '`' | null
  let stringStartOffset = -1;
  let escaped = false;

  for (let i = 0; i < text.length; i++) {
    const ch = text[i];
    if (inString === '"') {
      if (escaped) {
        escaped = false;
        continue;
      }
      if (ch === '\\') {
        escaped = true;
        continue;
      }
      if (ch === '"') {
        inString = null;
        stringStartOffset = -1;
      }
      continue;
    }
    if (inString === '`') {
      if (ch === '`') {
        inString = null;
        stringStartOffset = -1;
      }
      continue;
    }
    if (ch === '"' || ch === '`') {
      inString = ch;
      stringStartOffset = i + 1;
    }
  }

  if (!inString || stringStartOffset < 0) {
    return null;
  }

  const beforeString = text.slice(0, stringStartOffset - 1);
  // Match either tw.Class("..." or tw.ClassWhen(<expr>, "..."
  const inTwClass = /\btw\.Class\(\s*$/.test(beforeString);
  const inTwClassWhen = /\btw\.ClassWhen\([^;{}]*,\s*$/.test(beforeString);
  if (!inTwClass && !inTwClassWhen) {
    return null;
  }

  const contentUpToCursor = text.slice(stringStartOffset);
  const wsMatch = /(?:^|\s)([^\s]*)$/.exec(contentUpToCursor);
  const rawToken = wsMatch ? wsMatch[1] : '';

  // Find the last ':' outside [...] so stacked variants like "md:hover:bg-" work seamlessly.
  let bracketDepth = 0;
  let lastColonIdx = -1;
  for (let i = 0; i < rawToken.length; i++) {
    const c = rawToken[i];
    if (c === '[') bracketDepth++;
    else if (c === ']' && bracketDepth > 0) bracketDepth--;
    else if (c === ':' && bracketDepth === 0) lastColonIdx = i;
  }

  const segment = lastColonIdx >= 0 ? rawToken.slice(lastColonIdx + 1) : rawToken;
  const replaceStartOffset = document.offsetAt(position) - segment.length;
  const replaceRange = new vscode.Range(document.positionAt(replaceStartOffset), position);

  return {
    rawToken,
    segment,
    hasVariantPrefix: lastColonIdx >= 0,
    replaceRange
  };
}

function makeItem(label, kind, detail, replaceRange, isSnippet, insertText) {
  const item = new vscode.CompletionItem(label, kind);
  item.detail = detail;
  item.range = replaceRange;
  if (isSnippet && insertText) {
    item.insertText = new vscode.SnippetString(insertText);
  }
  return item;
}

function provideTwClassCompletions(document, position) {
  const ctx = findTwClassContext(document, position);
  if (!ctx) {
    return undefined;
  }

  const items = [];
  const seg = ctx.segment;

  // 1. Variant prefixes (always available, supports stacking like dark:md:hover:aria-expanded:)
  for (const v of VARIANTS) {
    const item = makeItem(
      v.label,
      vscode.CompletionItemKind.Keyword,
      `GWFW tw variant: ${v.detail}`,
      ctx.replaceRange,
      Boolean(v.snippet),
      v.insertText
    );
    item.sortText = `1_${v.label}`;
    items.push(item);
  }

  // 2. Color-prefixed utilities: expand full palette when user has typed a color prefix
  const matchedColorPrefix = COLOR_PREFIXES.find((p) => seg.startsWith(p));
  if (matchedColorPrefix) {
    for (const colorName of ALL_COLORS) {
      const tok = `${matchedColorPrefix}${colorName}`;
      const item = makeItem(
        tok,
        vscode.CompletionItemKind.Color,
        `GWFW tw color utility (${matchedColorPrefix.slice(0, -1)})`,
        ctx.replaceRange
      );
      item.sortText = `0_${tok}`;
      items.push(item);
    }
  } else {
    // Provide curated color utilities at top-level without flooding the list.
    for (const p of COLOR_PREFIXES) {
      for (const sc of SPECIAL_COLORS) {
        const tok = `${p}${sc}`;
        const item = makeItem(tok, vscode.CompletionItemKind.Color, 'GWFW tw color utility', ctx.replaceRange);
        item.sortText = `2_${tok}`;
        items.push(item);
      }
      for (const fam of ['slate', 'gray', 'blue', 'indigo', 'emerald', 'amber', 'rose', 'cyan']) {
        for (const shade of FEATURED_SHADES) {
          const tok = `${p}${fam}-${shade}`;
          const item = makeItem(tok, vscode.CompletionItemKind.Color, 'GWFW tw color utility', ctx.replaceRange);
          item.sortText = `2_${tok}`;
          items.push(item);
        }
      }
    }
  }

  // 3. Static & layout/spacing/gradient utilities
  for (const u of STATIC_UTILITIES) {
    const kind = u.startsWith('bg-gradient-') ? vscode.CompletionItemKind.Color : vscode.CompletionItemKind.Value;
    const item = makeItem(u, kind, 'GWFW tw.Class utility', ctx.replaceRange);
    item.sortText = `2_${u}`;
    items.push(item);
  }

  return items;
}

function resolveFwRunner(workspaceDir) {
  const cmdFwMod = path.join(workspaceDir, 'cmd', 'fw', 'go.mod');
  if (fs.existsSync(cmdFwMod)) {
    return {
      command: 'go',
      args: ['run', '.', 'vet', '--json'],
      cwd: path.join(workspaceDir, 'cmd', 'fw'),
      fallbackCwd: workspaceDir,
      useGoRunInCmdFw: true
    };
  }
  return {
    command: 'fw',
    args: ['vet', '--json'],
    cwd: workspaceDir,
    useGoRunInCmdFw: false
  };
}

function mapSeverity(sev) {
  switch ((sev || '').toLowerCase()) {
    case 'error':
      return vscode.DiagnosticSeverity.Error;
    case 'warning':
      return vscode.DiagnosticSeverity.Warning;
    default:
      return vscode.DiagnosticSeverity.Information;
  }
}

function runFwVetCommand(diagnosticCollection, outputChannel) {
  const folders = vscode.workspace.workspaceFolders;
  if (!folders || folders.length === 0) {
    vscode.window.showWarningMessage('GoWebFrameWerks: Open a workspace folder to run fw vet.');
    return;
  }
  const rootDir = folders[0].uri.fsPath;
  outputChannel.show(true);
  outputChannel.appendLine(`[fw vet] Scanning ${rootDir}...`);

  const tryCmdFw = fs.existsSync(path.join(rootDir, 'cmd', 'fw', 'go.mod'));
  const execCmd = (cmd, args, cwd, onDone) => {
    cp.execFile(cmd, args, { cwd, maxBuffer: 10 * 1024 * 1024 }, onDone);
  };

  const handleOutput = (err, stdout, stderr) => {
    let parsed = null;
    if (stdout && stdout.trim()) {
      try {
        parsed = JSON.parse(stdout);
      } catch (_) {
        parsed = null;
      }
    }

    if (!parsed) {
      if (err) {
        outputChannel.appendLine(`[fw vet] Error: ${stderr || err.message}`);
        vscode.window.showErrorMessage(`fw vet failed: ${err.message}`);
      }
      return;
    }

    diagnosticCollection.clear();
    const byUri = new Map();
    const diags = Array.isArray(parsed.diagnostics) ? parsed.diagnostics : [];

    for (const d of diags) {
      const relFile = d.file || '';
      const absFile = path.isAbsolute(relFile) ? relFile : path.join(rootDir, relFile);
      const uri = vscode.Uri.file(absFile);
      const lineIdx = Math.max(0, (d.line || 1) - 1);
      const colIdx = Math.max(0, (d.col || 1) - 1);
      const pos = new vscode.Position(lineIdx, colIdx);
      const range = new vscode.Range(pos, pos);
      const msg = d.hint ? `${d.message} (Hint: ${d.hint})` : d.message;
      const diag = new vscode.Diagnostic(range, msg, mapSeverity(d.severity));
      diag.source = 'fw vet';
      if (d.code) {
        diag.code = d.code;
      }
      const key = uri.toString();
      if (!byUri.has(key)) {
        byUri.set(key, { uri, items: [] });
      }
      byUri.get(key).items.push(diag);
      outputChannel.appendLine(`[${d.code || 'FW-VET'}] ${relFile}:${d.line || 1}: ${d.message}`);
    }

    for (const entry of byUri.values()) {
      diagnosticCollection.set(entry.uri, entry.items);
    }

    const scanned = parsed.data && typeof parsed.data.filesScanned === 'number' ? parsed.data.filesScanned : '?';
    outputChannel.appendLine(`[fw vet] Completed: ${diags.length} diagnostic(s) across ${scanned} file(s).`);
  };

  execCmd('fw', ['vet', '--json'], rootDir, (err, stdout, stderr) => {
    if (err && err.code === 'ENOENT' && tryCmdFw) {
      const cmdDir = path.join(rootDir, 'cmd', 'fw');
      const runner = resolveFwRunner(rootDir);
      // Run tools.RunVet via `go test` fallback only if `fw` binary is missing, or `go run ./cmd/fw` when in root module.
      execCmd('go', ['run', './cmd/fw', 'vet', '--json'], rootDir, (goErr, goOut, goErrText) => {
        if (goErr && !goOut) {
          execCmd(runner.command, ['run', '.', 'vet', '--json'], cmdDir, handleOutput);
          return;
        }
        handleOutput(goErr, goOut, goErrText);
      });
      return;
    }
    handleOutput(err, stdout, stderr);
  });
}

function provideGwfwTasks() {
  const folders = vscode.workspace.workspaceFolders;
  if (!folders || folders.length === 0) {
    return [];
  }
  const folder = folders[0];
  const makeTask = (subcmd, problemMatchers) => {
    const def = { type: 'gwfw', command: subcmd };
    const exec = new vscode.ShellExecution(`fw ${subcmd}`);
    const task = new vscode.Task(def, folder, `fw ${subcmd}`, 'gwfw', exec, problemMatchers);
    if (subcmd === 'vet' || subcmd === 'check') {
      task.group = vscode.TaskGroup.Test;
    } else if (subcmd === 'build') {
      task.group = vscode.TaskGroup.Build;
    }
    return task;
  };
  return [
    makeTask('vet', ['$fw-vet']),
    makeTask('check', ['$fw-vet']),
    makeTask('build', []),
    makeTask('test', [])
  ];
}

function activate(context) {
  const diagnosticCollection = vscode.languages.createDiagnosticCollection('fw-vet');
  const outputChannel = vscode.window.createOutputChannel('GoWebFrameWerks');

  const completionProvider = vscode.languages.registerCompletionItemProvider(
    { language: 'go', scheme: 'file' },
    { provideCompletionItems: provideTwClassCompletions },
    '"', '`', ' ', ':', '-'
  );

  const vetCommand = vscode.commands.registerCommand('gwfw.vet', () => {
    runFwVetCommand(diagnosticCollection, outputChannel);
  });

  const taskProvider = vscode.tasks.registerTaskProvider('gwfw', {
    provideTasks: provideGwfwTasks,
    resolveTask: (task) => task
  });

  context.subscriptions.push(
    diagnosticCollection,
    outputChannel,
    completionProvider,
    vetCommand,
    taskProvider
  );
}

function deactivate() {}

module.exports = {
  activate,
  deactivate,
  findTwClassContext,
  provideTwClassCompletions
};
