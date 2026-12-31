import { useState } from "react";
import { Outlet, useOutletContext } from "react-router";

/** What /stacks is searched by, and its setter. */
type StacksSearch = [search: string, setSearch: (search: string) => void];

// /stacks and every page below it. What the list is searched by is held here,
// above them, so coming back from a stack, by its link or by the browser's
// Back, finds the list searched as it was left.
export default function StacksLayout() {
  return <Outlet context={useState("")} />;
}

export function useStacksSearch(): StacksSearch {
  return useOutletContext<StacksSearch>();
}
