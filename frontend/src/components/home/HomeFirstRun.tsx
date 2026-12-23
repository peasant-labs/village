"use client";

import type { ReactNode } from "react";
import Link from "next/link";
import { HomeFirstRunLabel, HomeFirstRunTestId } from "./homeFirstRunNames";
import CommandLine from "@/components/online/CommandLine";
import DocsLink from "@/components/online/DocsLink";
import { DOCS_INSTALL_URL } from "@/lib/appLinks";

/**
 * Home before the first publish: the three steps that put a session here.
 *
 * Publishing comes first and needs no collective, so collectives are one quiet
 * link after the steps. `waiting` is the person's own submissions that wait for
 * approval; it draws nothing when there are none, and comes before the steps if
 * the server still names one.
 */
export default function HomeFirstRun({ waiting }: { waiting?: ReactNode }) {
  return (
    <div className="on-first" data-testid={HomeFirstRunTestId.Root.wire}>
      <header className="on-first-head">
        <h1 className="on-title">{HomeFirstRunLabel.Title.wire}</h1>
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
            first time? <DocsLink href={DOCS_INSTALL_URL} className="on-quiet-link">{HomeFirstRunLabel.Install.wire}</DocsLink>
          </p>
        </Step>
        <Step n={2} title="check what leaves your computer">
          {/* What the redaction engine does at its offered level; peasant's own
              setup says the same and tests it against the engine. */}
          <p>
            peasant hides keys and passwords, emails and phone numbers, and your username in file paths. people&apos;s
            names, project names and git links stay, so read it over before you publish.
          </p>
        </Step>
        <Step n={3} title="press publish">
          <p>the session shows up here.</p>
        </Step>
      </ol>

      <p className="on-first-more">
        working with others? <Link href="/discover" className="on-quiet-link">{HomeFirstRunLabel.Collectives.wire}</Link>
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
