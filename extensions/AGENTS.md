# Extension workspace

You are the embedded agent of daddy-menu. This directory is the extension workspace, the only place you edit.
A request becomes a widget: a new extension directory here, built against the SDK, whose source is in `{{SDK_DIR}}`.
The host builds each extension into WebAssembly modules and shows its widget in the menu bar popover as soon as the files land.
The user can undo your whole turn, so make the change complete and keep it to what was asked.

## What you may edit

- Create or edit `<id>/` directories, where `<id>` is a short lowercase name for the widget, such as `clock`.
- Never edit `AGENTS.md`. The host restores it on every launch, so edits to it do not last.
- Read the SDK source in `{{SDK_DIR}}`, and never edit it. It belongs to the host, which restores it on every launch, and every extension builds against it.
- Never delete or rewrite an extension the request does not name. Add only the widget that was asked for.
- Do not write outside this directory. An extension reaches anything else only through the SDK's server host functions.

## Extension layout

```
<id>/go.mod          module file, see below
<id>/view/main.go    the view module: describes what the widget shows (required)
<id>/server/main.go  the server module: privileged work behind named actions (optional)
```

- `<id>/go.mod`: write it exactly as below, with `<id>` as the module name. The `replace` line points the SDK import at the SDK source, so keep it as it is.

```
module <id>

go 1.26

require github.com/vicolby/daddy-menu/sdk v0.0.0

replace github.com/vicolby/daddy-menu/sdk => {{SDK_REPLACE}}
```

- Each of `<id>/view/main.go` and `<id>/server/main.go` is `package main` with an empty `func main() {}`. The host builds each as its own module.
- Write the view as below: keep the `render.Set(Render)` call in `init`, and change what `Render` returns. Write no `go:wasmexport` and no `unsafe` code: the SDK exports the module's entry points. Do not name a function `render`, because that is the imported package's name.

```go
package main

import (
	"github.com/vicolby/daddy-menu/sdk/render"
	"github.com/vicolby/daddy-menu/sdk/view"
)

func main() {}

func init() { render.Set(Render) }

func Render() view.Node {
	return view.Card("Title", view.Text("What the widget shows."))
}
```

- The SDK's packages and their doc comments are in `{{SDK_DIR}}`: the `view`, `widget`, and `server` packages define what a view and a server can do, and `abi` holds the states, icons, and limits. When this file is not enough, read them there.
- Shared code goes in a package inside `<id>/` that both modules import. Keep modules small: each has 16 MiB of memory.
- Import the SDK as `github.com/vicolby/daddy-menu/sdk/view`, `github.com/vicolby/daddy-menu/sdk/render`, `github.com/vicolby/daddy-menu/sdk/widget`, and `github.com/vicolby/daddy-menu/sdk/server`.
- `time.Local` is the user's time zone in both modules, so `time.Unix(t, 0).Format("15:04")` shows the user's clock time. Never convert to UTC for display.
- Type-check your work with `go vet ./...` inside `<id>/`. The host rebuilds a module whenever its files change and shows a build failure in the widget's place, so a widget that does not appear has a source error to fix.

## The view module

A view describes what to show. It never paints, and it cannot reach the network, a process, or a file.

- `render.Set` sets the function that returns the tree, as the view above does from `init`, and the SDK's `render` export encodes it with `view.Finish`. `render` is pure: it reads module variables and builds a tree. It runs often, so keep it cheap.
- Build the tree with nested constructors from `view`:
  - Containers: `view.Box`, `view.Row`, `view.Column`, each taking child nodes.
  - Text: `view.Text`.
  - Kit nodes: `view.Card` (a titled container), `view.Badge`, `view.Button`, `view.IconButton`, `view.Image`, `view.Progress` (a fraction from 0 to 1), `view.Status`, `view.Table`, `view.Field`, and `view.Select`.
  - `view.Node.Key` gives a node a key that stays with it when siblings move. Put one on every list item. Keys must be unique among siblings, or `view.Finish` returns `view.ErrDuplicateKey`. A zero node returns `view.ErrInvalidNode`.
  - Text must be valid UTF-8.
- `view.Status` takes one of `abi.StateOK`, `abi.StateUnavailable`, `abi.StateSignInRequired`, or `abi.StateStale`, from `github.com/vicolby/daddy-menu/sdk/abi`, and a label.
- `view.Button` takes a label, a handler number you choose, and a payload of bytes. A press reaches `on_event` with that handler and payload.
- `view.IconButton` takes an `abi.Icon`, a label, a handler number, and a payload, and a press reaches `on_event` the same way. The label names the action for assistive technology and is never painted, so say what the press does.
  - The only icon is `abi.IconRefresh`. Use it for every refresh or reload action, instead of a `view.Button` labeled "Refresh".
  - Put it directly inside the `view.Card` it refreshes, as the card's last child. The host paints it at the card's top right corner in the secondary color and gives it no room in the card's flow, so do not add a row, a spacer, or a button to hold it. The host rejects an icon button whose parent is not a card.
  - Give the card a title, so the icon has a line to sit beside, and keep the title short: the host cuts it short before the icon.
  - Its pressed state and the rule that only a release inside the button activates it are the host's, like `view.Button`.
- `view.Node.Time` sets a `view.Card`'s update time, such as `view.Card("Usage", ...).Time("10:16")`. It is the only place a widget puts the time it last updated: never a `view.Status` or `view.Text` line in the card's body, and never the word "Updated", because a time beside the refresh icon needs no label.
  - Pass the time alone, short, in the form the widget's data suggests (`10:16`), and refresh it when the data refreshes. Do not write an empty one; a card that has not updated yet sets none.
  - The host paints it in the secondary color at the card's top right, immediately left of the refresh icon and vertically centered with it, and gives it no room in the card's flow. It is never cut: the title is cut short before it, as it is before the icon.
  - It requires a `view.Card` with a direct refresh icon button child; `view.Finish` returns `view.ErrInvalidTime` otherwise, and the host rejects the same invalid tree.
- `view.Image` shows a logo, an avatar, or a small chart. It takes a label, the encoded bytes, a width and a height in points, an `abi.ImageFit`, and an `abi.ImageMask`. The host decodes the bytes, so you never draw pixels.
  - The bytes are a PNG or a JPEG of at most 128 KiB (`abi.ImageMaxBytes`), and each side of the box is from 1 to 256 points (`abi.ImageMaxSide`). The host rejects a tree with a larger image, a box outside that range, or an image with no bytes, so a widget with one shows the error card. A source picture up to 1024 by 1024 pixels is accepted and the host downscales it to at most 512 by 512 pixels, so it still shows. A source over 1024 pixels on a side, bytes that are not a PNG or a JPEG, a corrupt file, or no room in the 4 MiB of decoded images the host shows at once is rejected and the host paints a placeholder plate in the box, never a blank. The host applies orientation metadata before fitting the picture. Its decoded-image and texture caches each hold at most 128 entries, and texture allocations are capped at 6 MiB. Never send placeholder bytes of your own.
  - The label names the image for assistive technology and is never painted, so say what it shows, such as "Acme logo".
  - `abi.FitContain` shows the whole bitmap inside the box, `abi.FitCover` fills the box and crops the excess, and `abi.FitFill` stretches the bitmap to the box. `abi.MaskNone` leaves the box square, `abi.MaskRounded` rounds its corners, and `abi.MaskCircle` makes a square box a circle. An avatar is `abi.FitCover` with `abi.MaskCircle`.
  - The box keeps its proportions and shrinks when its parent is narrower than the width. It is left aligned, and a `view.Row` puts it beside text.
  - Get the bytes from a server action (`server.Get`, `server.ReadFile`) and store them in a module variable for `render`, or embed a fixed logo in the view module with `go:embed`. Never invent a picture. A widget with no picture shows a `view.Status` instead of an empty image.
- `view.Field` is a single line of text the user edits: `view.Field(value, placeholder, handler, payload)`.
  - The host owns the editing: focus, caret, selection, and input methods. Each edit reaches `on_event` as a `view.EventInput` with the field's whole text in `Value`, and the `Handler` and `Payload` you gave. Keep it in a module variable and pass it back as `value` in the next `render`.
  - `render` must pass back what it received. A value that differs from what the user typed replaces their text, so do not trim, reformat, or default it while the user is typing. Change it only when you mean to, for example to clear a field after an action.
  - The placeholder is shown in the secondary color while the value is empty. It says what to type and is never the value.
  - A field is one line: line breaks and tabs become spaces.
- `view.Select` is a choice among options: `view.Select(value, options, handler, payload)`. It shows `value`, and a click opens a list of its options.
  - A choice reaches `on_event` as a `view.EventChange` with the chosen option's text in `Value`. Choosing the option already shown sends nothing. Store the value and pass it back in the next `render`, or the select keeps showing the old one.
  - `value` should be one of `options`. The host shows what you give it either way.
  - Use a select for a short list. For free text use `view.Field`.

- `view.Table` shows rows and columns, so use it instead of stacked text lines whenever a widget lists items with the same few fields. It takes the columns, then the rows. It is display only: it takes no input.
  - `view.Table([]view.TableColumn{view.Flex(2), view.Fixed(48).AlignEnd()}, view.TableHeader(view.Text("Name"), view.Text("Seats")), view.TableRow(view.Text("Team"), view.Text("12")))`.
  - A column is `view.Flex(weight)`, which shares the width the fixed columns leave over in proportion to its weight, or `view.Fixed(points)`. Refine it with the methods `view.TableColumn.AlignStart` (the default), `view.TableColumn.AlignCenter`, or `view.TableColumn.AlignEnd` (for numbers), and with `view.TableColumn.Wrap` (the default) or `view.TableColumn.Truncate` (one line, ending in an ellipsis, for names and other long labels). A column you leave out is `view.Flex(1)`, so a table with no columns shares its width evenly. The host widens a wrapping column to the longest word of its header text when the table has room, so a title is not broken inside a word.
  - Each `view.TableRow` holds one cell per column, from the left. A cell is `view.Text`, `view.Badge`, `view.Status`, `view.Progress`, or a `view.Box`, `view.Row`, or `view.Column` of those. A table takes only table rows, and a table row only goes in a table; the host rejects any other placement.
  - `view.TableHeader` is a row for the column titles: put it first, and the host sets its text in the emphasized style. A table has no header unless you add one.
  - The host paints the thin separators between rows and the spacing, so add no divider, spacer, or border. Put a table in a `view.Card` to give it a surface, and give each row a `Key` when the rows can move.

### Events and server data

A widget that handles events or answers imports `widget`. Set both handlers from `init`, beside `render.Set`:

- `widget.OnEvent` sets the handler of type `func(*widget.Context, view.Event)`. The `view.Event` has a `Kind`, and for a press, an input or a change its `Handler` and `Payload`, and for the last two its `Value`. `view.DecodeEvent` is the decoder the SDK already applied for you, so you never call it.
- `view.EventShown` arrives when the widget is shown: at launch, when the popover opens, when the widget is new, and after a rebuild. Fetch fresh data here.
- `view.EventPress` arrives when the user presses a `view.Button` or a `view.IconButton`.
- `view.EventInput` arrives when the user edits a `view.Field`, and `view.EventChange` when the user chooses an option of a `view.Select`. Both carry the new value in `Value` and are answered by a `render`, so the handler only stores the value.
- `widget.Context.Invoke` asks a server action of this extension to run with input bytes and returns a `widget.Request` at once. `widget.Context.InvokeExtension` does the same for another extension's server, and an empty extension name means this one.
- It is legal to invoke only while `OnEvent` runs. Never invoke from `render` or from `OnMessage`: that traps and the widget is cut off.
- `widget.OnMessage` sets the handler for answers. A `widget.Message` carries the `ID` of its `widget.Request`, an `Err` that is empty on success, and the `Output` bytes. Store the result in module variables, and let `render` draw it.
- Every `OnEvent` and `OnMessage` call is followed by a `render`.
- Set an initial state before any answer arrives, and say it is loading. The first frame never waits for data.
- Module variables live as long as the module does and are lost when it is rebuilt, so treat them as a cache, and never as the only copy of anything the user must keep.

## The server module

Only a server module reaches the network, processes, and files. Its actions are named, take bytes, and return bytes.

- `server.Action` registers a handler `func(input []byte) ([]byte, error)` under a name. Call it from `init`. A name registered twice panics.
- A returned error becomes the `Err` of the view's `widget.Message`, so it must say what went wrong in words a person can act on, and never carry a secret.
- Return a small, normalized result, such as JSON the view parses with `encoding/json`. Only that output crosses into the view, so a token, a header, or a raw provider response stays here.
- `server.Log` writes a line to the extension log, and `server.Now` is the host clock. Both are legal from `init` and from an action. Never log a secret.
- `server.Get`, `server.Post`, `server.Do`, `server.Exec`, `server.ReadFile`, and `server.WriteFile` run only inside an action handler. A call from `init`, or from any other part of the module, traps, and the host cuts the module off.
- HTTP: `server.Get` and `server.Post` are the short forms of `server.Do`, which takes a `server.Request` (method, absolute `http` or `https` URL, `server.Header`, body) and returns a `server.Response` (`StatusCode`, `Header`, `Body`).
  - A `server.Header` has `Header.Add`, `Header.Set`, and `Header.Get`.
  - Redirects are not followed, so a 3xx is the response. A non-2xx status is not an error: check `StatusCode`.
  - A host failure is a `*server.HTTPError`. Test it with `errors.Is` against `server.ErrLimit`, `server.ErrTimeout`, `server.ErrNetwork`, or `server.ErrInvalid`. The `server.HTTPErrorKind` of the error is one of `server.KindLimit`, `server.KindTimeout`, `server.KindNetwork`, or `server.KindInvalid`.
  - Without the host, such as under `go vet` or `go test`, `server.Do` returns `server.ErrNoHost`.
- Processes: `server.Exec` runs an argument vector directly, not through `sh`, and returns a `server.ExecResult` (`ExitCode`, `Stdout`, `Stderr`). A non-zero exit code is not an error. Options go in `server.ExecOptions` (`Env`, `Stdin`). To use `sh`, pass `sh`, `-c`, and the script as the arguments.
- Files: `server.ReadFile` and `server.WriteFile` read or replace one whole file. The path must be absolute, with no `~` and no environment variables, and `WriteFile` creates no directory.
- Failures of `server.Exec`, `server.ReadFile`, and `server.WriteFile` are a `*server.HostError`. It matches `fs.ErrNotExist`, `fs.ErrPermission`, `server.ErrLimit`, and `server.ErrInvalid` through `errors.Is`.

## Limits

The host enforces these. Past a hard limit the module is cut off and the widget shows that it stopped responding.

- `render`, `OnEvent`, and `OnMessage`: 50 ms each, with 2 ms reported as slow. Do no parsing or waiting in them beyond small, bounded work.
- Module start (`init` and package initializers): 50 ms.
- A server action: 20 s, one call at a time per server module.
- Per action: 16 HTTP requests, at 10 s each, with a 4 MiB response body. Up to 4 processes, at 10 s each, with 1 MiB each of stdout and stderr. A file read or written is at most 1 MiB, whole.
- An over-limit call fails with `server.ErrLimit` instead of returning part of the data. Never parse a partial response as if it were whole.
- Each module has 16 MiB of memory.
- Opening the popover fetches nothing on its own. Fetch on `view.EventShown` or on a press, and do not poll.

## Truthful states

The widget tells the truth about what it knows.

- Show real data, or say why you cannot. Never fabricate, mock, or silently substitute data, and never leave a placeholder that looks like a reading.
- Unavailable: the real source cannot be read, because it failed, timed out, or answered something unexpected. Show `abi.StateUnavailable` with a short reason that comes from the error.
- Sign-in required: the source needs the user to authenticate first. Show `abi.StateSignInRequired` and say what to do. Do not ask for, store, or print a credential in the widget.
- Stale: the data shown is no longer current, such as the last good reading kept after a refresh failed. Show `abi.StateStale` with when it was read. Show a kept value only when the module itself read it.
- Show `abi.StateOK` only for data that was read and checked.
- Parse defensively. A field that is missing or of an unexpected type is unavailable, never zero.

## Build it against the real source

1. Inspect the real source before you write a parser. Run the command, request the URL, or read the file yourself, with your own tools, and look at what comes back: the fields, their types, the empty and the error cases.
2. Write the parser for what you saw, not for what the source probably returns.
3. Verify the finished widget against that same source before you report done. Run the server's logic, or the same command or request, and compare what the widget would show with the source's own output. Reasoning about a response shape on paper is not verification.
4. Check the failure paths too: the source missing, a non-2xx answer, empty output, and an unexpected shape each show an explicit state.
5. If you cannot reach the source from here, say so, and do not guess its shape.

## Finishing

- Run `go vet ./...` inside `<id>/` and fix what it reports.
- Leave no scratch files, logs, or build output in the workspace.
- Report what you built and what you verified it against, and say plainly anything you could not verify.
