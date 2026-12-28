import { useEffect, useRef, type CSSProperties, type ReactNode } from "react";

/** Calls onClose on Escape and on clicks outside of its parent, which holds the control that opens it. */
export function Popover({ className, style, onClose, children }: { className: string; style?: CSSProperties; onClose: () => void; children: ReactNode }) {
  const ref = useRef<HTMLDivElement>(null);
  const close = useRef(onClose);
  close.current = onClose;
  useEffect(() => {
    const onPointer = (e: PointerEvent) => {
      if (!ref.current?.parentElement?.contains(e.target as Node)) close.current();
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== "Escape") return;
      e.stopPropagation();
      // The focus would be lost with what has it, so it goes back to the control.
      if (ref.current?.contains(document.activeElement)) ref.current.parentElement?.querySelector("button")?.focus();
      close.current();
    };
    document.addEventListener("pointerdown", onPointer, true);
    document.addEventListener("keydown", onKey, true);
    return () => {
      document.removeEventListener("pointerdown", onPointer, true);
      document.removeEventListener("keydown", onKey, true);
    };
  }, []);
  return (
    <div className={className} style={style} ref={ref}>
      {children}
    </div>
  );
}
