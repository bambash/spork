# Chat

This page shows you how to chat with a model on this machine. It also shows you how to set the instructions
and the limits of a conversation, and how to edit your last message.

## Choose the model

1. Open the **Chat** page.
2. Select the model button in the message box. It shows the name of the model that gets the next message.
3. Select a model in the list.
4. Send a message. If the model is not loaded, Spork loads it first.

- The loaded model is first in the list, with the badge **Loaded**.
- Every other model shows its size and, when Spork knows it, its memory fit.
- A model that cannot load shows the reason, and you cannot select it.
- The line above the message box says what a send does. It names the model that Spork unloads first.
- The button is off while a reply runs and while a message waits for a model.
- To add a model or an engine, select **Open Models**.

## Wait for a model to load

Spork keeps one model loaded. When you send a message to another model, Spork does these steps:

1. It waits until the loaded model has finished its replies, for up to 30 minutes.
2. It unloads the loaded model.
3. It loads the new model with its saved launch settings.
4. It sends your message.

The place of the reply shows the current step. Your message stays in the message box until the model is ready.

| If you do this during the load | Result |
|---|---|
| Select **Stop** while a load that you started from this page waits behind the loaded model | Spork cancels the load and does not send your message. The page says which model is loaded. |
| Select **Stop** after the load has started, or for a load that another window started | The load goes on, and Spork does not send your message. The line above the message box says that the model keeps loading, and where to stop it: select **Unload** on the **Models** page. |
| Open another page or another conversation | The load goes on, and Spork does not send your message. |
| Reload the page | The load goes on. The message box is empty. |

- If the loaded model is pinned, Spork asks before it unloads the model.
- If the load fails, the page shows the reason and the next step. Your message stays in the message box.
- The choice stays on the new model. To load it again, select **Send**, or select **Load again** when the page shows it.
- After **Send again** or **Try again**, **Load again** sends that message again. The text in the box stays.

## See how much of the prompt is read

A long prompt takes time before the first word of the reply. During that time, the place of the reply shows how much of the prompt the engine has read, such as **Reading the prompt: 42% (12,000 of 28,000 tokens)**.

- The numbers come from the engine. They move in steps, so they can stand still for a few seconds.
- The page shows **Waiting for the reply** for an engine that does not report them, such as vLLM.

## Set the instructions and the limits

1. Select **Settings** in the message box.
2. Type the values in the fields. Each field is empty at first, so the model chooses the value.
3. Close the panel. Select **Settings** again, or press Escape.

| Field | What it does | Accepts |
|---|---|---|
| **Instructions for this conversation** | Tells the model how to answer. Spork sends the text with each message. | Up to 20,000 characters |
| **Temperature** | Sets how varied the replies are. | A number from 0 to 2 |
| **Longest reply** | Sets the longest reply, in tokens. The thinking counts too. | A whole number from 1 to 4194304 |

Spork applies the values when the panel closes. A value that Spork does not accept shows an error and is not used. The field keeps its earlier value, and the other fields still apply.

The **Settings** button shows a mark until you fix the value.

Spork saves the settings with the conversation. A reply that reaches the longest reply shows the
note "The reply reached its length limit."

Before the first message, the settings and the chosen model stay in this browser tab. A visit to another page keeps them. A reload, a new conversation, or the opening of a saved conversation clears them.

## Turn thinking off

Some models think before they answer. The **Thinking** switch in the message box turns this off for a conversation.

- The switch is on at first, so the model decides.
- A change counts from the next message.
- Spork saves the switch with the conversation.
- The switch shows only for a loaded model that can turn thinking off in a request. Spork does not show it for a vLLM model.
- To see the switch for another model, load the model first.

Some models still write a short thinking block when the switch is off. Spork shows that block as it shows any thinking.

## Edit your last message

1. Point to your last message, and select **Edit**. On a touch screen, the button always shows.
2. Change the text in the message box.
3. Press Enter.
4. If the reply has text, Spork asks before it replaces the reply. Select **Replace and send**.

- The new message and its reply replace the earlier ones. Spork keeps no copy of them.
- To leave the message as it was, press Escape or select **Cancel**.
- **Edit** is off while a reply runs, while a message waits for a model, and while no model is selected.
- If the conversation has one message and you did not rename it, its title changes with the message.

## Use the keys

| Key | Action |
|---|---|
| Enter | Sends the message. |
| Shift+Enter | Starts a new line. |
| Escape | Closes an open panel. With no panel open, and the focus in the message box, stops a reply that runs, or a message that waits for a model. |
| Escape, during an edit | Closes an open panel. With no panel open, and the focus in the message box, cancels the edit. |
