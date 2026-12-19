import { cn } from "@/lib/utils";
import { Highlighted } from "./SearchPicker";

// A path cut in the middle, so both ends stay: the start says whose, the last
// segment says which, and in a list of one repository's modules the last
// segment is what tells rows apart. The start gives way first, down to its
// ellipsis; only then is the last segment cut, from its end. Cutting is style
// alone: the whole value is the title, and the text, though in two boxes, so
// a link around it names it with its own aria-label, and find-in-page can't
// match across the cut (the title and a copy button carry the whole value).
//
// hits are the indices of the letters a filter matched, marked as the
// templates list marks them, on whichever side of the cut they fall.
export default function MiddleCut({ value, hits = [], className }: { value: string; hits?: number[]; className?: string }) {
  const slash = value.lastIndexOf("/");
  const head = slash > 0 ? value.slice(0, slash) : "";
  const tail = slash > 0 ? value.slice(slash) : value;
  const start = head.length;
  return (
    <span title={value} className={cn("flex min-w-0 whitespace-nowrap", className)}>
      {head && (
        <span className="min-w-4 truncate">
          <Highlighted text={head} hits={hits.filter((index) => index < start)} markClassName="font-medium" />
        </span>
      )}
      {/* A cap rather than a shrink: any shrink at all would cut the last
          segment while the start still had room to give. */}
      <span className="shrink-0 truncate" style={{ maxWidth: head ? "calc(100% - 1rem)" : "100%" }}>
        <Highlighted text={tail} hits={hits.filter((index) => index >= start).map((index) => index - start)} markClassName="font-medium" />
      </span>
    </span>
  );
}
