# Extensions describe view trees and the shell draws them

A view module returns a view tree built from a fixed node set and the host component kit, and the shell lays out and paints it; no extension code runs per frame, and extensions cannot draw arbitrary pixels.
This keeps extension code off the frame path, lets the popover paint every widget from retained trees in its first frame, and keeps every widget on the component kit.
The accepted cost is expressiveness: a new visual primitive is a host change, and the shell has to build text input, accessibility, and the component kit that a browser engine gave baby-menu for free.
