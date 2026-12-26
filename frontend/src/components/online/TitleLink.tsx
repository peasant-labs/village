"use client";

import { useEffect, useId, useRef, useState } from "react";
import Link from "next/link";
import { TitleLinkLabel } from "@/components/online/titleLinkLabel";

/**
 * A row's title as its link, held to two lines. A title that needs more gets a
 * button that shows the rest in place, so a keyboard and a touch screen reach
 * the same words a pointer would. The link's name is always the whole title.
 */
export default function TitleLink({ href, title }: { href: string; title: string }) {
  const link = useRef<HTMLAnchorElement>(null);
  const id = useId();
  const [cut, setCut] = useState(false);
  const [open, setOpen] = useState(false);

  // Whether two lines are enough depends on the column's width, so it is
  // measured, and measured again whenever the column changes. An open title is
  // whole, so it keeps the button it was opened with.
  useEffect(() => {
    const element = link.current;
    if (element == null || open || typeof ResizeObserver === "undefined") return;
    const measure = () => setCut(element.scrollHeight > element.clientHeight + 1);
    const watcher = new ResizeObserver(measure);
    watcher.observe(element);
    return () => watcher.disconnect();
  }, [open, title]);

  return (
    <>
      <Link ref={link} id={id} href={href} className={open ? "on-title-link" : "on-title-link is-short"}>
        {title}
      </Link>
      {cut && (
        <button type="button" className="on-title-more" aria-expanded={open} aria-controls={id} onClick={() => setOpen(!open)}>
          {(open ? TitleLinkLabel.Close : TitleLinkLabel.Open).wire}
        </button>
      )}
    </>
  );
}
