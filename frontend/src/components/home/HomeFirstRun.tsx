"use client";

import type { ReactNode } from "react";
import Link from "next/link";
import CommandLine from "@/components/online/CommandLine";
import DocsLink from "@/components/online/DocsLink";
import { DOCS_INSTALL_URL } from "@/lib/appLinks";

/**
 * Home before the first publish: the three steps that put a session here.
 *
 * Publishing comes first and needs no collective, so collectives are one quiet
 * link after the steps. Somebody who has published nothing can still have
 * submissions to review, so what waits for them (`waiting`, which draws nothing
 * when nothing does) comes before the steps.
 */
export default function HomeFirstRun({ waiting }: { waiting?: ReactNode }) {
  return (
    <div className="on-first" data-testid="home-empty-state">
      <header className="on-first-head">
        <h1 className="on-title">publish your first session</h1>
        <p className="on-lede">only you can read it until you add a collective.</p>
      </header>

      {waiting}

      <ol className="on-first-steps">
        <Step n={1} title="open a session in peasant">
          <div className="on-commands">
            <CommandLine where="in claude code" command="/peasant" primary />
            <CommandLine where="any other harness" command="peasant web start" />
          </div>
          <p>
            first time? <DocsLink href={DOCS_INSTALL_URL} className="on-quiet-link">install peasant</DocsLink>
          </p>
        </Step>
        <Step n={2} title="check what leaves your computer">
          <p>peasant hides keys and passwords, emails and names, file paths, and project names.</p>
        </Step>
        <Step n={3} title="press publish">
          <p>the session shows up here.</p>
        </Step>
      </ol>

      <p className="on-first-more">
        working with others? <Link href="/discover" className="on-quiet-link">browse collectives</Link>
      </p>
    </div>
  );
}

function Step({ n, title, children }: { n: number; title: string; children: ReactNode }) {
  return (
    <li>
      {/* the list already says the number to a screen reader */}
      <span className="on-first-n tabular-nums" aria-hidden="true">
        {n}
      </span>
      <div className="on-first-body">
        <h2 className="on-h2">{title}</h2>
        {children}
      </div>
    </li>
  );
}
