import { StrictMode } from "react";
import { createRoot } from "react-dom/client";

// The order matters: the tokens first, then the faces, then the element
// defaults that use both.
import "./ui/tokens.css";
import "./ui/fonts.css";
import "./ui/base.css";

import { App } from "./App";

const root = document.getElementById("root");
if (!root) {
  throw new Error("index.html has no #root element");
}
createRoot(root).render(
  <StrictMode>
    <App />
  </StrictMode>,
);
