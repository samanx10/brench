# Accessibility

brench's site, docs and web UI aim to meet WCAG 2.2 at level AA. This page says what that covers, what is known not to work yet, and how to tell us about a problem.

Last reviewed: 2026-12-27. This statement is the project's own assessment; no outside audit has been done.

## What we do

- **Keyboard first.** Every link, button, tab, menu and control works with the keyboard, and the focus ring is always visible. A "Skip to content" link is the first thing on every page. In the docs, press `/` or `Ctrl+K` (`⌘K` on a Mac) to search.
- **Charts have text.** Every chart on the site has the same numbers as a table or as text next to it. Charts never use colour alone: the hidden part of a latency distribution is hatched as well as red.
- **Contrast.** Body text and controls meet a contrast ratio of at least 4.5:1, in both the light and the dark theme. Chart marks meet at least 3:1 against their background.
- **Motion.** If your system asks for reduced motion, the demos show their final state at once and nothing moves on its own. The controls still work.
- **Zoom and small screens.** Pages work at 200% zoom and down to 320 pixels wide without sideways scrolling of the page. Long commands scroll or wrap inside their own box.
- **Copy feedback.** Copy buttons confirm with text on the button and announce "Copied" to screen readers.
- **Plain language.** Every number in brench's terminal output, reports and web UI comes with a one-line explanation, and the docs avoid jargon or define it in the [glossary](../guide/glossary.md).
- **Theme.** A light and a dark theme, following your system setting until you pick one.

## Known limitations

- The terminal output of brench uses colour and box drawing. Pass `--no-color`, or set `NO_COLOR`, for plain text; `--json` and `--md` give the full result in machine- and screen-reader-friendly form.
- Some long reference tables, such as the full flag list in the CLI reference, scroll sideways inside their frame on narrow screens.
- The case-study images (posters and social cards) are pictures of numbers. The numbers they show are also in the text of each case study.

## Tell us about a problem

If something on the site, in the docs or in brench itself is hard or impossible to use, please [open a GitHub issue](https://github.com/samanx10/brench/issues/new?title=Accessibility%3A+) and say which page or command, what you expected, and what assistive technology you use, if any. We aim to reply within a week. Accessibility bugs are treated as bugs, not as feature requests.
