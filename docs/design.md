# Finglass design direction: "Kontoauszug, modern"

Approved by the user on 2026-11-08; v2 approved on 2026-11-14 (see "v2" below). FinDesk has the same direction (its `docs/design.md`); a change to a rule here
goes there too.

## Subject

A German household's books: accounts, bookings, receipts, the tax year. One careful owner who reads numbers. The
app shows where the money stands and what needs doing, with the calm precision of a bank statement.

## Colour

| Token          | Light     | Dark      |
|----------------|-----------|-----------|
| ink            | `#1C2733` | `#E6EAEE` |
| slate          | `#5B6875` | `#9AA5B1` |
| paper          | `#FFFFFF` | `#1A2129` |
| desk           | `#EEF1F4` | `#11161C` |
| rule           | `#DDE2E7` | `#2C3540` |
| petrol         | `#0F6E74` | `#4FB3B9` |
| selected-fill  | `#E4EBEF` | `#232D37` |
| selected-accent| `#DCE6EE` | `#1E3A44` |
| control-fill   | `#E6EAEE` | `#26303A` |
| control-fill-hover | `#E1E6EA` | `#2F3A45` |
| control-border | `#8A96A3` | `#6B7886` |
| inflow         | `#1E7B4F` | `#5CC28F` |
| alert          | `#B3261E` | `#F2867E` |
| caution        | `#9A5B00` | `#E0A54A` |

### Colour roles

| Role | Token | Use |
|---|---|---|
| Ink | `Theme.text` | content, row titles, outgoing amounts, figures ≥ 0 |
| Slate | `Theme.muted-text` | secondary lines, labels, column headers, inactive icons, chevrons |
| Accent | `Theme.primary` | **only** interactive text (text buttons, links), focus rings, selection bars, the period arrows |
| Inflow | `Theme.money-in` / `success` | incoming money, success states that aren't money |
| Alert | `Theme.error` | negative balances, errors, destructive actions |
| Caution | `Theme.caution` | warnings, "steuerrelevant", open-task counts |
| Control edge | `control-border` | the edge of fields, checkboxes and the search field (at least 3:1 against paper); dividers stay `rule` |

Amount colours: a booking going out is ink with a leading minus; a booking coming in is inflow with "+"; a balance
is ink when ≥ 0 and alert when < 0, except a loan, which is ink with its minus; a total that is negative only because
of loans follows the loan rule. Totals of expenses are ink, never red.

## Type

IBM Plex Sans (bundled). Every text follows the role table; use the tokens by role, never a literal size or weight
(the only exception is the bank monogram).

| Role | Token | Size/weight | Use |
|---|---|---|---|
| Figure | `Type.amount-*` / `Type.headline-*` | 24/600 | KPI figures, the statement result, the period title (Dashboard month, Reports year) |
| Page / dialog title | `Type.title-large-*` | 20/600 | top-bar page title, settings section title, **every dialog title**, empty-state titles |
| Card title | `Type.title-medium-*` | 16/600 | card and panel titles, the bank name on Accounts, document detail title, the compact figures above the Transactions list |
| Navigation | `Type.title-medium-size`; settings `Type.body-large-size` | 16/400 (600 selected); settings 15/500 | the main sidebar items; the settings section list |
| Row title | `Type.label-*` | 14/500 | names in lists, buttons |
| Body | `Type.body-*` | 14/400 | normal text, amounts in rows (amount rows use 14/500, see below) |
| Secondary | `Type.body-small-*` | 13/400 | second lines, notes, help text under fields |
| Small label | `Type.label-small-*` | 13/500 | column headers, KPI labels, group headers, counts next to a title, chips |
| Caption | `Type.caption-*` | 12/500 | chart axis labels and badge counters only |

Row amounts are one choice everywhere: `Type.body-size` with `Type.title-small-weight` (14/500), the majority in
Accounts, Transactions, and the Dashboard's upcoming and recent lists. Amounts right-aligned in table columns.
German amounts are written `2.450,37 €`.

## Shape and surfaces

One paper surface per page region, divided by hairlines (`rule`), instead of many equal cards. Radius 8 for
surfaces, dialogs, buttons, fields and toolbar controls; no pills for filter controls. No shadows except dialogs and
menus.

Buttons are filled rounded rectangles without an outline: `control-fill` with ink content for quiet and toolbar
actions, `primary` with `on-primary` content for the one primary action. A filled toggle that is on uses the accent.
Icon buttons in page headers and toolbars are filled 36 px squares with a 20 px ink icon; row actions stay
transparent. Toolbar dropdowns use the same fill, height and radius, with the label followed by a small chevron. The
search field is a 36 px paper field with a 1 px `divider` outline, accent while focused. Period navigation is a pair
of 40 px outlined round arrows around a 24/600 title.

Selection normally stays `selected-fill` plus a 3 px petrol bar on the leading edge. Settings section rows are the
exception: an 8 px `selected-accent` tint with ink text and no bar. The main sidebar keeps the phase 1 style
(neutral fill plus bar). Destructive icons in slate; alert only on hover and in the confirmation.

## Charts

Charts follow the same roles; colour is chosen by the job it does, and the palette is checked with a validator, not
by eye.

- **Forms.** Part-to-whole (spending by category, tax-deductible by category) is `CategorySplit`: a thin 8 px bar,
  fully rounded, 2 px gaps between segments, and one row per category in the same order (dot, name, share, amount),
  extra categories folded into a muted "more" row in `divider`. No donuts. Income against expenses is
  `IncomeExpenseChart`; a balance over time is the balance line (Transactions, account detail). A single number is a
  figure, not a chart.
- **Marks.** Bars at most 24 px wide, a 4 px rounded data end and a square base, 2 px between neighbours. Lines 2 px
  with an 8 px end dot in a 2 px surface ring and the last value as a direct label. Area fills a flat 10 % wash.
  Gridlines and axes 1 px hairlines in `divider`. Axis labels use one money format per axis (whole euros, `€0` too)
  and are never clipped. The balance paths stretch their 700 × 200 viewbox over the plot (`fit: fill`), and the
  end dot uses the same mapping.
- **Colour.** Income bars `chart-in`, expense bars `chart-out`, balance lines `primary`. Categories wear their own
  colour on marks only; text stays ink or slate. Budget meters show state: `primary`, `caution` when over or ahead of
  the month, filled from the left.
- **Category palette.** `repo::categories::COLORS` is 24 colours: six hues (orange, blue, yellow, magenta, violet,
  aqua) in four tones, ordered so neighbours differ in hue. In that order it passes the checks in light and dark:
  every colour in the lightness band and above the chroma floor, worst neighbouring pair ΔE 9.6 for colour-blind
  readers and 16.2 for full colour vision. One aqua is below 3:1 on white, which the rows' names and values make up
  for. Green and red are not category colours, because they mean money in and alert. Users can still pick any
  colour, and existing categories keep theirs. Within a chart, segments are ordered by amount, so any two colours can
  end up side by side; the gaps and the labelled rows carry identity.
- **Hover.** The income/expense chart shows a band and a tooltip (inverse surface, 8 px radius) for the hovered
  month; every value is also readable without it (the Reports tables, direct labels).

## The signature element

The Dashboard opens with the month's reconciliation set like the foot of a bank statement: one right-aligned column
of figures — Übertrag, + Eingänge, − Ausgänge, ± Umbuchungen — a rule, then Verfügbar. It must add up exactly for the
shown month, in the primary currency only; loans, net worth and other currencies stay outside the column.

## v2 (2026-11-14)

Same palette, type, surfaces and signature. v2 changes how state, edges and figures are shown.

- **Control edges.** Fields, checkboxes and the search field use `control-border` (3:1 or more against paper in both
  themes, WCAG 1.4.11). Hairline dividers and card edges stay `rule`.
- **State in words.** No state is shown by colour alone: every coloured dot, badge, bar or tint that means something
  also has text (visible, or an accessible name where the text would repeat what the row says). Status lines use the
  role colours on a light wash with an icon: inflow for ready, caution for "needs you", slate for off.
- **Per-bank state on Accounts.** No global sync banner. Each online bank card shows one status line ("Ready to sync ·
  tested <date>", "Run Test connection first", "Not in Sync all") and its next action as a quiet button ("Sync now"
  or "Test connection"). The bank monogram appears on the bank header only, not on each account row; mixed lists
  (the Transactions account panel) keep it.
- **Results lead with a verdict.** A check's result (Test connection) opens with a verdict chip (GO / NO-GO), one
  sentence and the next step; then the bank's messages; then details (counts, codes) and the trace action.
- **One main currency per figure.** A figure shows the primary currency at its size; other currencies follow on one
  slate line below (`+ $35.97`), never wrapped into the figure. The same everywhere figures appear.
- **One category pattern.** Every part-to-whole by category (Dashboard, Reports' tax list, category analysis) uses
  `CategorySplit` rows.
- **One main action per panel.** A detail panel has at most one `primary` button; others are quiet; destructive
  actions are a slate icon (alert on hover) that asks before acting.
- **Helper text at the field.** Rules and errors sit directly under their field and are linked with
  `aria-describedby`; counters update while typing.
- **Motion.** Menus, hover and the sidebar move in 120–200 ms; with "Reduce motion" on, nothing animates.
- **Narrow windows.** Below 960 px the sidebar collapses on its own (the collapsed state already exists).
- Accessibility check: Playwright runs axe (WCAG 2.1 A/AA) on the main states in light and dark and fails on serious
  or critical findings.

## Phases

0. Tokens: move colour and radius literals into the design tokens (`frontend/src/styles/tokens.css`) with no visual
   change (screenshots byte-identical).
1. Palette, selection, amount colours, radii, page title, quiet destructive icons — app-wide.
2. Dashboard reconciliation block and calmer KPI band.
3. Page details: Accounts (no disabled Sync pills while sync is unavailable), Transactions (account panel width,
   select-all placement, "new" dots), Reports (tax list layout, distinct category hues), Settings (rules list).
4. v2 (see above), in the steps listed in `docs/PLAN.md` under "Design v2".
