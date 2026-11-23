# New Instance dialog redesign: mockups (#245)

Design-phase mockups for [#245](https://github.com/vadimzharov/agenthive/issues/245):
the Create/Edit dialog as a step-by-step flow with a live Hive preview. They are
not the real app. The capability list in the mockup is hardcoded; the real dialog
would render it from the capability catalog (#191).

- `mockup.html`: a clickable prototype (plain HTML + JS, no build step). Serve the
  folder and open it, for example `python3 -m http.server 8765` and then
  <http://localhost:8765/mockup.html>. The top bar switches Create/Edit, desktop/narrow
  width and owner/admin role. Query parameters jump to a specific state, see `boot()` at the
  end of the file.
- `NN-*.png`: screenshots of each step and state, referenced from the design comment on #245.
