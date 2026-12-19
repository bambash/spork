import { StrictMode } from "react";
import { createRoot } from "react-dom/client";

// The order matters: the tokens first, then the faces, then the element
// defaults that use both.
import "./ui/tokens.css";
import "./ui/fonts.css";
import "./ui/base.css";

import { App } from "./App";
import { createApi } from "./api/provider";

// The session starts before anything renders: it takes a login code out of
// the address first, before any request leaves and before any other code
// reads the address.
const api = createApi();
api.start();

const root = document.getElementById("root");
if (!root) {
  throw new Error("index.html has no #root element");
}
createRoot(root).render(
  <StrictMode>
    <App api={api} />
  </StrictMode>,
);
