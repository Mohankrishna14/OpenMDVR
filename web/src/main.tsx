import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { BrowserRouter } from "react-router-dom";
import App from "./App";
import "./index.css";
// Apply the saved theme and listen to prefers-color-scheme (see lib/theme.ts).
import "./lib/theme";
// English (India) + Asia/Kolkata defaults for dates and numbers.
import "./lib/locale";
// i18n must be imported before App so all components have access to translations.
import "./i18n";

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <BrowserRouter>
      <App />
    </BrowserRouter>
  </StrictMode>,
);
