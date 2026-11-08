# All extensions run as module instances inside the one core process

Every extension module runs as its own wazero instance inside the core, not as its own process.
Wasm already gives each instance separate linear memory and a separate import list, so per-process isolation would multiply memory for no extra boundary.
The accepted cost is that the core is one failure domain for extension hosting: a bug in the Wasm runtime or a host function restarts the core and every extension with it, and the shell's retained trees keep the popover truthful while it does.
