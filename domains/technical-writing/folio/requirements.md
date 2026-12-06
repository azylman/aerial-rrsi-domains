# Folio Documentation Portal Audit and Refactor

## Context

Folio is an in-memory key-value cache with optional disk snapshots. Its static documentation site lives in this repository (`index.html`, `docs/guide.html`, `docs/reference.html`, and `styles.css`). The current site was assembled quickly and has structural, visual, navigation, and writing issues.

## Deliverables

Audit and refactor `index.html`, `docs/guide.html`, `docs/reference.html`, and `styles.css` so the documentation portal is clean, readable, keyboard-friendly, and well-structured:

1. **Page structure and navigation**:
   - Replace generic wrapper `<div>` layout containers with proper structural HTML elements for header, navigation, main content, and footer on every page.
   - Provide keyboard users a direct way to jump past repeated navigation to the main content area on every page.
   - Distinguish multiple navigation regions clearly when a page has more than one navigation block.
   - Fix heading levels and capitalization on every page so each page has a clean, logical document outline.

2. **Styling, focus visibility, and dual-theme readability**:
   - Ensure keyboard focus indicators are clearly visible across interactive elements in `styles.css`.
   - Support both light and dark color themes in `styles.css` with comfortable, high-contrast foreground and background color pairs.

3. **Graphics and media**:
   - Ensure the architecture diagram SVG is understandable to assistive technologies, decorative icon SVGs are hidden from assistive technologies, and every image element has appropriate alternative text.

4. **Editorial quality, safety, and reference clarity**:
   - Rewrite informal or dismissive phrasing and replace vague link labels with descriptive text.
   - Fix any broken internal links across all pages.
   - Ensure destructive cache-clearing instructions (`folio flush --all`) warn operators clearly before the command is shown, format CLI commands as code, and use consistent placeholder conventions for user-supplied tokens.
   - Present the configuration reference in `docs/reference.html` using a proper semantic HTML table with column headers.
