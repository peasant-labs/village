"use client";

import { useId, type ReactNode } from "react";
import { ViewMenu } from "./ViewMenu";

/** One choice in a part of the menu. */
export interface MenuOption<Value> {
  key: string;
  value: Value;
  label: string;
  count?: number;
  /** The label is a name somebody wrote, so its case stays as it is. */
  ownCase?: boolean;
}

export type MenuPart<Value> =
  | { id: string; label: string; choose: "one"; options: readonly MenuOption<Value>[]; value: Value; onChange: (value: Value) => void }
  | { id: string; label: string; choose: "many"; options: readonly MenuOption<Value>[]; value: readonly Value[]; onChange: (value: Value[]) => void };

/** Keeps one part's value and options of the same type while the list mixes parts. */
export function menuPart<Value>(part: MenuPart<Value>): MenuPart<unknown> {
  return part as unknown as MenuPart<unknown>;
}

/** One button that opens a panel of named parts, each with radios or checkboxes. */
export default function PartsMenu({ label, value, icon, align, parts, testId }: {
  label: string;
  value?: string;
  icon?: ReactNode;
  align?: "start" | "end";
  parts: readonly MenuPart<unknown>[];
  testId?: string;
}) {
  const base = useId();
  return (
    <ViewMenu label={label} value={value} icon={icon} title={label} align={align} testId={testId}>
      {() => (
        <div className="on-parts">
          {parts.map((part) => (
            <div key={part.id} className="on-part" role={part.choose === "one" ? "radiogroup" : "group"} aria-label={part.label}>
              <span className="on-mlabel" aria-hidden="true">{part.label}</span>
              {part.options.map((option) => {
                const checked = part.choose === "one" ? part.value === option.value : part.value.includes(option.value);
                const pick = () => part.choose === "one"
                  ? part.onChange(option.value)
                  : part.onChange(checked ? part.value.filter((value) => value !== option.value) : [...part.value, option.value]);
                return (
                  <label key={option.key} className="on-mi">
                    <input
                      type={part.choose === "one" ? "radio" : "checkbox"}
                      name={part.choose === "one" ? `${base}-${part.id}` : undefined}
                      className={part.choose === "one" ? "is-radio-dot" : "check-box"}
                      checked={checked}
                      onChange={pick}
                    />
                    <span className={option.ownCase ? "on-mi-label on-keep-case" : "on-mi-label"}>{option.label}</span>
                    {option.count !== undefined && <span className="on-k">{option.count.toLocaleString("en-US")}</span>}
                  </label>
                );
              })}
            </div>
          ))}
        </div>
      )}
    </ViewMenu>
  );
}
