# The view/server privilege split is enforced by the import table, with one generic invoke

Each extension builds into an unprivileged view module and an optional privileged server module, and the split is enforced by which host functions each module can import rather than by convention as in baby-menu: a view module that wants the network has no function to call.
A view reaches its server actions only through one generic `invoke`, answered asynchronously, and callable only while handling user input or a shown event; `render` and the handler for server results cannot invoke.
New capability arrives as a new, versioned host function for every extension, never as a function for one widget.

## Consequences

Because a server result can never start another fetch, a view cannot loop, and data is fetched only when a person acts or a widget is shown.
Widgets keep no polling loop of their own; data that must stay current while the popover is closed comes from a declared background task.
