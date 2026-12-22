# Chat

This page shows you how to chat with a loaded model. It also shows you how to set the instructions
and the limits of a conversation, and how to edit your last message.

## Choose the model

1. Open the **Chat** page.
2. Select the model button in the message box. It shows the name of the model that answers.
3. Select a model in the list. The next message goes to that model.

The list holds the loaded models. The button is off while a reply runs.

- While a model loads, you can send a message. Spork sends it to the model when the model is ready.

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

## Turn thinking off

Some models think before they answer. The **Thinking** switch in the message box turns this off for a conversation.

- The switch is on at first, so the model decides.
- A change counts from the next message.
- Spork saves the switch with the conversation.
- The switch shows only for a loaded model that can turn thinking off in a request. Spork does not show it for a vLLM model.

Some models still write a short thinking block when the switch is off. Spork shows that block as it shows any thinking.

## Edit your last message

1. Point to your last message, and select **Edit**. On a touch screen, the button always shows.
2. Change the text in the message box.
3. Press Enter.
4. If the reply has text, Spork asks before it replaces the reply. Select **Replace and send**.

- The new message and its reply replace the earlier ones. Spork keeps no copy of them.
- To leave the message as it was, press Escape or select **Cancel**.
- **Edit** is off while a reply runs and while no model is ready.
- If the conversation has one message and you did not rename it, its title changes with the message.

## Use the keys

| Key | Action |
|---|---|
| Enter | Sends the message. |
| Shift+Enter | Starts a new line. |
| Escape | Closes an open panel. With no panel open, and the focus in the message box, stops a reply that runs. |
| Escape, during an edit | Closes an open panel. With no panel open, and the focus in the message box, cancels the edit. |
