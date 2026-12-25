import { createRoot } from "react-dom/client";
import "./styles/prism-tokens.css";
import { App } from "./app/App";
import { ErrorBoundary } from "./components/ui/ErrorBoundary";
createRoot(document.getElementById("root")!).render(
  <ErrorBoundary>
    <App />
  </ErrorBoundary>,
);
