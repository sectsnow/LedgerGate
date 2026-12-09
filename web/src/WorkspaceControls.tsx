import React, { useEffect, useRef } from "react";
import { CircleAlert, CircleCheck, CircleHelp, CirclePause, CircleX, Clock3, FileText, Inbox, LoaderCircle, Wallet, X } from "lucide-react";

const statusNames: Record<string, string> = {
  ok: "正常",
  low: "余额偏低",
  error: "采集异常",
  pending: "等待采集",
  paused: "已暂停",
  sent: "已送达",
  local: "本地记录",
  failed: "发送失败",
};
const statusIcons: Record<string, typeof CircleCheck> = {
  ok: CircleCheck, low: Wallet, error: CircleAlert, pending: Clock3,
  paused: CirclePause, sent: CircleCheck, local: FileText, failed: CircleX,
  partial: CircleAlert, cancelled: CircleX,
};

export function Badge({
  status,
  children,
  title,
}: {
  status: string;
  children?: React.ReactNode;
  title?: string;
}) {
  const Icon = statusIcons[status] || CircleHelp;
  return (
    <span className={`badge ${status}`} title={title}>
      <Icon size={12} aria-hidden="true" />
      {children || statusNames[status] || status}
    </span>
  );
}
export function Empty({
  title,
  detail,
  action,
  icon = <Inbox size={25} aria-hidden="true" />,
}: {
  title: string;
  detail?: string;
  action?: React.ReactNode;
  icon?: React.ReactNode;
}) {
  return (
    <div className="empty">
      <div className="empty-symbol">
        {icon}
      </div>
      <h3>{title}</h3>
      {detail && <p>{detail}</p>}
      {action}
    </div>
  );
}
export function Button({
  busy,
  children,
  ...props
}: React.ButtonHTMLAttributes<HTMLButtonElement> & { busy?: boolean }) {
  return (
    <button {...props} disabled={busy || props.disabled}>
      {busy ? <LoaderCircle size={16} className="spin" /> : null}
      {children}
    </button>
  );
}
export function Field({
  label,
  children,
  hint,
}: {
  label: string;
  children: React.ReactNode;
  hint?: string;
}) {
  const id = React.useId();
  return (
    <div className="field">
      <label htmlFor={id}>{label}</label>
      {React.Children.map(children, (child) => {
        if (
          React.isValidElement<{ id?: string; "aria-describedby"?: string }>(
            child,
          ) &&
          typeof child.type === "string" &&
          ["input", "select", "textarea"].includes(child.type)
        ) {
          return React.cloneElement(child, {
            id,
            "aria-describedby": hint ? `${id}-hint` : undefined,
          });
        }
        return child;
      })}
      {hint && <small id={`${id}-hint`}>{hint}</small>}
    </div>
  );
}
export function Dialog({
  title,
  children,
  close,
  className,
}: {
  title: string;
  children: React.ReactNode;
  close: () => void;
  className?: string;
}) {
  const ref = useRef<HTMLDialogElement>(null);
  const titleID = React.useId();
  useEffect(() => {
    const dialog = ref.current;
    dialog?.showModal();
    return () => dialog?.close();
  }, []);
  return (
    <dialog
      ref={ref}
      className={className}
      onCancel={(event) => {
        event.preventDefault();
        close();
      }}
      aria-labelledby={titleID}
    >
      <header>
        <h2 id={titleID}>{title}</h2>
        <button className="icon-button" aria-label="关闭" onClick={close}>
          <X size={20} />
        </button>
      </header>
      {children}
    </dialog>
  );
}
