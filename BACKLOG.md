# Backlog

Ideas and planned work, roughly in priority order.

## Sticky menu for playback controls

Clicking Play/Pause, Next, Previous or Mute, or picking a player under Control, should leave the
menu open so the result shows in place, like the media controls in Control Center. Escape, a click
outside, or any other row still closes it.

A native `NSMenuItem` always closes the menu when clicked, so this needs a custom-view row:

- **menuet:** add a `KeepOpen` option to `Regular`. The row is drawn as a custom view, with the
  insets of `MenuetLabelView` and a hover highlight like `MenuetImageView`'s, plus its icon and
  checkmark. A click fires the action without `cancelTracking`, as positional `Image` rows already
  do.
- **brassy-menubar:** set `KeepOpen` on the transport rows, Mute and the Control picks. Rows that open
  a submenu (Server, Control) stay native. Rows that open a dialog ("Other…", Player Name) keep
  closing the menu.
- **Costs:** custom rows lose native keyboard navigation (arrow keys and Return) unless the view
  handles it, and the highlight and checkmark must match the system look in light and dark mode.
- **Alternative if the menu grows:** a popover-style panel with real buttons and sliders instead of
  `NSMenu`. Everything stays open, but it means leaving menuet's menu model, so it is a much bigger
  change.
