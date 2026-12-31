# Common form questions

Use this guide to ask the Owner, in one short interview, the questions employer forms often
ask and you may not guess. Work through Rolecall MCP. If the tools are unavailable, tell the
Owner and save nothing.

1. Call `read_form_answers`. `common` lists each question with its `key` and `state`:

   | State | Meaning |
   |---|---|
   | `saved` | The answer is in `answers`. Do not ask. |
   | `always_ask` | The Owner wants to be asked every time. Do not ask now. Unknown on a form. |
   | `unanswered` | No choice yet. Ask. |
   | `out_of_date` | Travel plans or current pay saved 30 days ago or more. Ask again. Unknown on a form. |
   | `ask_on_form` | Relatives at the company, or a declaration that the answers are true. Ask on each form. Never save it. |

2. List the `unanswered` and `out_of_date` questions, if any, and offer to go through them.
   Say that the Owner can stop at any point, and that visa, conviction, pay and travel
   answers are sensitive. Ask one question at a time. For each, offer three choices:

   - **Save an answer.** Call `set_form_answer` with its `key`, their words as `value`, the
     `revision` last read and `confirmed: true`. `consents.privacy_statement` takes `accept`
     or `decline`.
   - **Always ask me.** The same call with `value: "always_ask"`. If it replaces a saved
     answer, tell the Owner that earlier versions stay in Profile history and backups.
   - **Skip.** Save nothing. The question stays unanswered.

3. Save each choice before asking the next, using the `revision` the last call returned, so
   stopping loses nothing. Save only what the Owner chose, never an inference. If they give an
   answer but have not chosen to save it, ask before saving.
4. Say what was saved, without repeating sensitive values, and what is still unanswered.
