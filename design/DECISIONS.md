# Cockpit design decisions

## D-2026-12-12-01 · Board · Put waiting agents first (provisional, no designer)

Requested by the product owner on 2026-12-12.

Show waiting agents before active groups. Keep question counts separate from agent counts. Only link a live question when the crew, node and role match. Collapse inactive agents and preserve deliberate column and Session settings.

A single work can contain several tasks and requests. A waiting session can have no corresponding request. The roster therefore groups agents by state while Todo counts actionable cards. A filtered subset of active agents has no total of its own.

## D-2026-12-12-02 · Navigation · Keep primary actions visible (provisional, no designer)

Requested by the product owner on 2026-12-12.

Use the semantic colours in `web/src/styles/base.css`. Reserve amber for attention and keep unread document counts neutral. The selected Todo count measures 5.74 to 1 in dark mode and 4.95 to 1 in light mode against the selected tab.

Below 901 CSS pixels keep navigation at the bottom with 44 px targets. At less than 320 px of available width use two rows. Session starts open from 1440 px, with the user's desktop choice taking precedence.

Three rounds of visual review covered the desktop and phone layouts. The remaining tradeoff is unused space on a sparse desktop board with Session hidden.

## D-2026-12-12-03 · Owner attention and navigation

The owner should be able to identify the next decision without opening a session. A live question
takes precedence over a Todo request. Without a linked live question the first request uses the
same impact and age ordering as Todo. The Board carries the text of the question once. A task row
still links to the source. Checks and requests share an actionable count. Unread results stay separate.

This supersedes the wide-screen default in D-2026-12-02. My session starts closed and Workspace starts
with one pane. Keep deliberate choices. A crew and role identify a conversation, including the node
for a remote crew. Losing that identity stops delivery until a new explicit selection.

The second independent review rated the revised cockpit close to the desired look. Its sparse-board
case led to the request fallback and to removing routine idle notices from Ask Zmina. Desktop counts
gained weight and mobile actions gained space. Rows and profile links are sibling controls for keyboard
and assistive technology. The command palette and the two local readings keep the same organization
boundary as the board. Until morning is a reading of current signals only.
