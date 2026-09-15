import { useId, type ReactNode } from "react";
import { useModal } from "../useModal";

// A generic confirm dialog for actions that deserve a second look: the
// destructive, irreversible ones (deleting a report or the spend ledger) and
// the consequential ones (a paid bulk run, a repo-supplied prompt, a checkout,
// a spend reset). Escape cancels; confirming requires an explicit click on the
// action button — deliberately NOT bound to Enter, so a stray keypress can't
// trigger it. `danger` picks the red style; callers reserve it for what cannot
// be undone, so the colour stays a signal.
export function ConfirmDialog({
  title,
  message,
  confirmLabel,
  danger = true,
  extra,
  onConfirm,
  onCancel,
}: {
  title: string;
  message: string;
  confirmLabel: string;
  danger?: boolean;
  // Optional row between the message and the buttons — for a gate that can
  // offer more than yes/no (the repo-spec gate links the prompt viewer here).
  extra?: ReactNode;
  onConfirm: () => void;
  onCancel: () => void;
}) {
  // Escape means Cancel. The ARMED backdrop (useModal → useBackdropClose)
  // matters most on this dialog of all: it gates destructive and paid actions,
  // and a text-selection drag that ends on the backdrop must not dismiss it.
  const { ref, backdrop } = useModal({ onClose: onCancel });
  // The message is what an alertdialog must announce — the title names the
  // action, the message says what is lost or spent.
  const msgId = useId();

  return (
    <div className="overlay" {...backdrop}>
      <div
        className="dialog confirm-dialog"
        ref={ref}
        role="alertdialog"
        aria-modal="true"
        aria-label={title}
        aria-describedby={msgId}
        onClick={(e) => e.stopPropagation()}
      >
        <h2>{title}</h2>
        <p className="muted small-text" id={msgId}>{message}</p>
        {extra}
        <div className="dialog-actions">
          {/* Cancel is autofocused: the safe default for a destructive prompt. */}
          <button autoFocus onClick={onCancel}>
            Cancel
          </button>
          <button className={danger ? "danger" : "primary"} onClick={onConfirm}>
            {confirmLabel}
          </button>
        </div>
      </div>
    </div>
  );
}
