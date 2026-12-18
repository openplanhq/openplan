import React from "react";
import ReactDOM from "react-dom/client";
import { QueryClientProvider } from "@tanstack/react-query";
// From react-router, not the react-router/dom the v7 upgrade guide names: that
// one adds only ReactDOM.flushSync, for navigate(to, { flushSync: true }), which
// nothing here uses. And under Vitest it loads a second copy of the router,
// whose context the hooks can't see, so tests couldn't render what ships.
import { RouterProvider } from "react-router";
import { createQueryClient } from "./app/queryClient";
import { router } from "./app/router";
import "./styles.css";

const queryClient = createQueryClient();

ReactDOM.createRoot(document.getElementById("root")!).render(
  <React.StrictMode>
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  </React.StrictMode>
);
