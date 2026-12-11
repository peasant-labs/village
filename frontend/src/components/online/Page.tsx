"use client";

// A client module: the page frame is fairtrade's AppPage, and fairtrade's
// /ui entry runs client-only code, so it is reached through this boundary
// from server pages (the privacy notice, the not-found page) too.
import Link from "next/link";
import type { ReactNode } from "react";
import { collectiveTone } from "@/lib/collectiveTone";
import { AppPage } from "@/lib/ft-ui";

/**
 * The frame every online page body sits in: fairtrade's app page, which takes
 * the full width beside the sidebar with the same padding on the left and the
 * right, holding one column with an even rhythm between its parts.
 */
export function OnPage({
  children,
  tight = false,
  testId,
  label,
}: {
  children: ReactNode;
  /** Pages with a breadcrumb start a little higher. */
  tight?: boolean;
  testId?: string;
  label?: string;
}) {
  return (
    <AppPage className={tight ? "on-page is-tight" : "on-page"} data-testid={testId} aria-label={label}>
      {children}
    </AppPage>
  );
}

/** Where OnHead stacks to one column and its actions move to the left edge.
 *  Keep in step with the `.on-head` breakpoint in online.css. A menu among
 *  the actions opens from its start edge here, or it runs off the screen. */
export const ON_HEAD_STACKED = "(max-width: 767px)";

/** The page's title on the left, its actions on the right, one line under both. */
export function OnHead({
  title,
  loadingLabel,
  lede,
  actions,
  titleId,
}: {
  /** The page's title. Null while the page is reading it: the title's place
   *  shimmers, and the heading is named by `loadingLabel` until it arrives. */
  title: ReactNode | null;
  loadingLabel?: string;
  lede?: ReactNode;
  actions?: ReactNode;
  titleId?: string;
}) {
  return (
    <header className="on-head">
      <h1 className="on-title" id={titleId} aria-label={title == null ? loadingLabel : undefined}>
        {title ?? <span className="on-title-skel animate-shimmer" aria-hidden="true" />}
      </h1>
      {actions ? <div className="on-actions">{actions}</div> : null}
      {lede ? <p className="on-lede">{lede}</p> : null}
    </header>
  );
}

/** The trail above a page title: each step a link, the last one where you are. */
export function OnCrumb({ items }: { items: { label: ReactNode; href?: string }[] }) {
  return (
    <nav className="on-crumb" aria-label="breadcrumb">
      {items.map((item, index) => {
        const last = index === items.length - 1;
        return (
          <span key={index} className="on-row" style={{ gap: "var(--sp-2)" }}>
            {item.href && !last ? (
              <Link href={item.href} title={typeof item.label === "string" ? item.label : undefined}>
                {item.label}
              </Link>
            ) : (
              <span aria-current={last ? "page" : undefined}>{item.label}</span>
            )}
            {!last && <span aria-hidden="true">/</span>}
          </span>
        );
      })}
    </nav>
  );
}

/** One empty state for every surface: an icon tile, a title, at most one line, and actions. */
export function OnEmpty({
  icon,
  title,
  body,
  children,
  actions,
  testId,
  headingLevel = 2,
  className = "",
}: {
  icon: ReactNode;
  title: ReactNode;
  body?: ReactNode;
  /** Anything between the line and the actions, such as command lines. */
  children?: ReactNode;
  actions?: ReactNode;
  testId?: string;
  /** 1 where the state is the whole page (not found, a failed read), so its
   *  title is the page's heading. */
  headingLevel?: 1 | 2 | 3;
  className?: string;
}) {
  const Heading = headingLevel === 1 ? "h1" : headingLevel === 2 ? "h2" : "h3";
  return (
    <div className={`on-empty ${className}`.trim()} data-testid={testId}>
      <span className="on-ico-tile" aria-hidden="true">
        {icon}
      </span>
      <Heading>{title}</Heading>
      {body ? <p>{body}</p> : null}
      {children}
      {actions ? <div className="on-empty-actions">{actions}</div> : null}
    </div>
  );
}

/** A collective's colour square. Decorative: its name is always beside it. */
export function CollectiveSwatch({ id }: { id: string }) {
  return <span className="on-swatch" data-tone={collectiveTone(id)} aria-hidden="true" />;
}
