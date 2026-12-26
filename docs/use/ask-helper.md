# Ask helper

When an administrator has chosen a helper agent, an **Ask helper** button
appears on several pages. Use it to get help about what you see on screen,
without leaving the page or explaining where you are.

The helper answers from the built-in documentation, not from live agent
state. It sends the documentation for your current page along with your
question, so it understands the context.

## Where the button is

The **Ask helper** button appears on these pages:

- **Images** -- recipe editor and failed builds
- **New instance** dialog -- Agent, Repositories, Capabilities, Skills,
  Credentials, Network and Review steps
- **Edit agent** dialog -- same steps as the create dialog
- **Templates** -- Parameters step
- **Harness** -- the list view and a capability detail
- **Credentials** -- when creating or editing any credential kind
- **Network** -- the main page and the preset editor
- **Status tab** -- on an agent that failed to start

## Asking and follow-ups

The **Ask helper** panel opens beside the page or dialog. It never clears a
form or changes what you were doing.

1. Choose a suggested question or type your own in the text box.
2. Click **Ask**. The panel shows the question status while it waits.
3. When the answer arrives, read it and check it before you use it.
4. Ask a follow-up in the same conversation by typing in the text box and
   pressing **Ask** again. Follow-ups continue the same task, so the helper
   remembers what you already discussed.
5. Click **New question** to start a fresh conversation.

If you close the panel and reopen it, the conversation is saved in the
browser session.

## What is sent

Each place sends only the fields listed on the panel. The helper never
receives credential values, passwords, API keys, custom environment
variables, task instructions, or `opencode.json` contents.

**Show what is sent** expands a preview of the exact text the helper
receives. Larger content, such as a Dockerfile or log lines, can be
switched off with a checkbox. Long text is shortened automatically to fit
the 8 KiB limit.

The fields sent depend on the page:

| Page | Fields sent |
|---|---|
| Images, recipe editor | Recipe name, Dockerfile (can be switched off) |
| Images, failed build | Recipe name, Dockerfile (can be switched off), build error |
| New/Edit agent dialogs | Agent type, mode, which steps need attention, the message on screen, and the values shown on the current step |
| Templates | Agent type, mode, steps needing attention, parameter kinds |
| Harness list | Open tab |
| Harness capability detail | Capability name, built-in or custom, open tab, status, agents using it, settings |
| Credentials form | Credential kind (SSH, env, file, or registry), new or edit, message on screen |
| Network page | Ingress mode, egress mode, sign-in off, presets and attach modes, message on screen |
| Network preset editor | Preset name, attach mode, rules, host names, message on screen |
| Failed agent | Agent type, mode, phase, failed step, error, hint shown, recent log lines (can be switched off) |

## Panel states

The panel shows these states while a question is in progress:

- **Sending** -- the question is being sent to the server
- **Waiting to start** -- the question is queued; the panel shows how many
  questions are ahead
- **Working** -- the helper is generating an answer; the elapsed time is
  shown in seconds
- **Answered** -- the full answer is displayed with the time it took

These error states can appear:

- **Too slow** -- the helper did not answer within 60 seconds. Its model
  may be busy. You can click **Try again**.
- **Failed** -- the helper could not answer. Click **Try again**.
- **Cancelled** -- you cancelled the question.
- **Queue full** -- too many questions are waiting (the queue holds 10).
  Your question was not sent. Try again in a minute.
- **Already busy** -- you already have an open question. Wait or cancel it.
- **Helper stopped** -- the helper agent is not running. Ask an
  administrator to start it. While it is stopped, a link to the
  documentation for the current page is shown.
- **Helper unavailable** -- the helper cannot be reached right now. Try
  again later.
- **Conversation too old** -- the conversation has been closed. Start a
  new question.

## When the answer is wrong

The helper answers from the built-in documentation only. If it gives a
wrong or incomplete answer:

1. Check the documentation page it names -- the answer may be there even
   if the helper missed it.
2. Ask a more specific follow-up question.
3. If the documentation itself is missing the information, report it as a
   documentation issue.

The helper cannot inspect live AgentHive state, so it will not know about
agents, tasks, or settings that are not described in the documentation.

## Limits

- One waiting or running question per user at a time.
- The queue holds 10 tasks. When it is full, the question is not sent.
- Each question has a limit of 60 seconds. After that, the panel shows
  that the helper was too slow.
- An agent keeps its 20 newest tasks. Older conversations cannot be
  continued.

**Questions are not private.** The helper's owner and administrators can
read them. Do not include passwords, keys or other secrets in questions.
