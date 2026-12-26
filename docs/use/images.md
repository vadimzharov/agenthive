# Images and the Ask helper

Use the **Images** page to understand or fix a recipe and its builds. When an
administrator has chosen a helper, **Ask helper** appears in a recipe editor
and on a failed build.

Choose a suggested question or type your own. **Show what is sent** shows the
recipe name, Dockerfile, or failed build error that goes with your question.
Turn off the Dockerfile if it isn't needed. Long text is shortened to fit.
The helper only receives the fields shown in that preview.

The panel shows when your question is waiting, when the helper is working,
and the answer when it arrives. You can close the panel and reopen it in the
same tab without losing the question or answer. Use **New question** to start
another conversation. If a request was not sent, its text stays in the box.

**Questions aren't private.** The helper's owner and administrators can read
them. Do not include passwords, keys or other secrets. Answers come from the
helper's model, can take longer when it is busy, and should be checked before
you use them. The [Images guide for administrators](../admin/images.md#ask-about-a-recipe-or-failed-build)
has more about the context sent with each question.
