# GoWebFrameWerks (GWFW) VS Code Extension

Zero-dependency VS Code extension for **GoWebFrameWerks v1.1.0+**.

## Features

1. **Context-Aware `tw.Class("...")` / `tw.ClassWhen(..., "...")` Autocomplete**
   - GWFW utility tokens (`flex`, `grid-cols-*`, `p-*`, `gap-*`, `text-*`, `rounded-*`, `shadow-*`, `cursor-pointer`, `sr-only`, etc.).
   - Responsive breakpoints: `sm:`, `md:`, `lg:`, `xl:`, `2xl:`.
   - State variants: `hover:`, `focus:`, `focus-visible:`, `focus-within:`, `active:`, `disabled:`, `dark:`, `motion-reduce:`.
   - ARIA state variants: `aria-expanded:`, `aria-selected:`, `aria-disabled:`, `aria-checked:`, `aria-current:`, `aria-pressed:`, `aria-busy:`, `aria-hidden:`, `aria-readonly:`, `aria-required:`, `aria-invalid:`, `aria-[...]:`.
   - Gradient utilities: `bg-gradient-to-t|tr|r|br|b|bl|l|tl`, `bg-none`, `from-*`, `via-*`, `to-*`.
   - Full Tailwind palette swatches across `bg-`, `text-`, `border-`, `ring-`, `from-`, `via-`, and `to-`.

2. **Idiomatic v1.1.0 Go Snippets** (`snippets/gwfw.json`)
   - `fwcomp` — reactive component returning `h.Node`
   - `fwsig` — `rx.New` signal + `rx.NewMemo`
   - `fwstore` — `rx.NewStore` + `rx.FieldScoped` lens
   - `fwfor` — `h.For` keyed list rendering
   - `fwif` — `h.If` conditional rendering
   - `fwmenu` — `a11y.NewMenu` WAI-ARIA menu
   - `fwdialog` — `a11y.NewDialog` WAI-ARIA modal dialog
   - `fwroute` — `router.New` route handler + `router.Link`
   - `fwrpc` — typed `rpc.Query` / `rpc.Handle`
   - `fwtest` — headless `testkit.Mount` test

3. **`fw vet` Task, `$fw-vet` Problem Matcher & Command**
   - Command Palette: **GoWebFrameWerks: Run fw vet** (`gwfw.vet`) populates the VS Code **Problems** panel from `fw vet --json`.
   - Task type `"gwfw"` and `$fw-vet` problem matcher for `.vscode/tasks.json`:
     ```json
     {
       "version": "2.0.0",
       "tasks": [
         {
           "label": "fw vet",
           "type": "shell",
           "command": "fw vet",
           "problemMatcher": ["$fw-vet"]
         }
       ]
     }
     ```

## Installation (Local Development / Sideload)

Copy or symlink `editors/vscode` into your VS Code extensions directory:

- **Windows (PowerShell)**:
  ```powershell
  New-Item -ItemType Junction -Path "$env:USERPROFILE\.vscode\extensions\gowebframewerks-1.1.0" -Target (Resolve-Path .\editors\vscode)
  ```
- **macOS / Linux**:
  ```bash
  ln -s "$(pwd)/editors/vscode" "$HOME/.vscode/extensions/gowebframewerks-1.1.0"
  ```

Or launch an Extension Development Host directly from VS Code:

```bash
code --extensionDevelopmentPath=./editors/vscode .
```
