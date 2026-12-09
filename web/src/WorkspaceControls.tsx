import React from "react";
import * as DialogPrimitive from "@radix-ui/react-dialog";
import { ChevronLeft, ChevronRight, CircleAlert, CircleCheck, CircleHelp, CirclePause, CircleX, Clock3, FileText, Inbox, LoaderCircle, Search, Wallet, X } from "lucide-react";
import { protocolNames } from "./api";
import { Badge as UIBadge } from "./ui/badge";
import { Button as UIButton } from "./ui/button";
import { Input } from "./ui/input";
import { cn } from "./ui/utils";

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
  partial: CircleAlert, cancelled: CircleX, limited: CircleAlert,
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
    <UIBadge className={status} title={title}>
      <Icon size={12} aria-hidden="true" />
      {children || statusNames[status] || status}
    </UIBadge>
  );
}

export function ProtocolBadge({ protocol, fallback = "未知协议", children }: { protocol: string; fallback?: string; children?: React.ReactNode }) {
  return <UIBadge className="protocol-badge">{protocolNames[protocol] || protocol || fallback}{children}</UIBadge>;
}

export function MethodBadge({ method }: { method: "GET" | "POST" | "PUT" | "PATCH" | "DELETE" }) {
  return <code className="badge method-badge" data-method={method}>{method}</code>;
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
  variant = "inherit",
  ...props
}: React.ComponentProps<typeof UIButton> & { busy?: boolean }) {
  return (
    <UIButton {...props} variant={variant} disabled={busy || props.disabled} aria-busy={busy || props["aria-busy"]}>
      {busy && <LoaderCircle size={16} className="spin" aria-hidden="true" />}
      {children}
    </UIButton>
  );
}

export function SearchInput({ value, onValueChange, children, ...props }: Omit<React.ComponentProps<typeof Input>, "value" | "onChange" | "type" | "ref" | "children"> & {
  "aria-label": string;
  value: string;
  onValueChange: (value: string) => void;
  children?: React.ReactNode;
}) {
  const input = React.useRef<HTMLInputElement>(null);
  return (
    <div className="search">
      <Search size={16} aria-hidden="true" />
      <Input {...props} ref={input} type="search" value={value} onChange={event => onValueChange(event.target.value)} />
      {value && (
        <Button type="button" variant="ghost" className="search-clear" aria-label={`清空${props["aria-label"]}`} disabled={props.disabled} onClick={() => {
          onValueChange("");
          input.current?.focus();
        }}>
          <X size={14} aria-hidden="true" />
        </Button>
      )}
      {children}
    </div>
  );
}

export function Pagination({ page, pageSize, total, onPageChange, disabled }: {
  page: number;
  pageSize: number;
  total: number;
  onPageChange: (page: number) => void;
  disabled?: boolean;
}) {
  const pages = Math.max(1, Math.ceil(total / pageSize));
  return (
    <div className="pagination-controls" role="group" aria-label="分页">
      <Button type="button" variant="outline" size="sm" disabled={disabled || page <= 1} onClick={() => onPageChange(page - 1)}>
        <ChevronLeft size={15} aria-hidden="true" />上一页
      </Button>
      <span>第 {page} / {pages} 页</span>
      <Button type="button" variant="outline" size="sm" disabled={disabled || page >= pages} onClick={() => onPageChange(page + 1)}>
        下一页<ChevronRight size={15} aria-hidden="true" />
      </Button>
    </div>
  );
}

export function Field({
  label,
  children,
  hint,
}: {
  label: string;
  children: React.ReactNode | ((props: { id: string; "aria-describedby"?: string }) => React.ReactNode);
  hint?: string;
}) {
  const id = React.useId();
  const hintID = hint ? `${id}-hint` : undefined;
  return (
    <div className="field">
      <label htmlFor={id}>{label}</label>
      {typeof children === "function" ? children({ id, "aria-describedby": hintID }) : React.Children.map(children, (child) => {
        if (
          React.isValidElement<{ id?: string; "aria-describedby"?: string }>(
            child,
          ) &&
          (child.type === Input ||
            typeof child.type === "string" && ["input", "select", "textarea"].includes(child.type))
        ) {
          return React.cloneElement(child, {
            id,
            "aria-describedby": [child.props["aria-describedby"], hintID].filter(Boolean).join(" ") || undefined,
          });
        }
        return child;
      })}
      {hint && <small id={hintID}>{hint}</small>}
    </div>
  );
}
export function Dialog({
  title,
  children,
  close,
  className,
  dismissOnOutsideClick = false,
  closeDisabled = false,
}: {
  title: string;
  children: React.ReactNode;
  close: () => void;
  className?: string;
  dismissOnOutsideClick?: boolean;
  closeDisabled?: boolean;
}) {
  const [opener] = React.useState(() => document.activeElement);
  return (
    <DialogPrimitive.Root open onOpenChange={open => { if (!open && !closeDisabled) close(); }}>
      <DialogPrimitive.Portal>
        <DialogPrimitive.Overlay data-slot="dialog-overlay" className="workspace-dialog-overlay" />
        <DialogPrimitive.Content
          data-slot="dialog-content"
          className={cn("workspace-dialog", className)}
          aria-describedby={undefined}
          onPointerDownOutside={event => { if (!dismissOnOutsideClick) event.preventDefault(); }}
          onCloseAutoFocus={event => {
            if (opener instanceof HTMLElement && opener.isConnected) {
              event.preventDefault();
              opener.focus({ preventScroll: true });
            }
          }}
        >
          <header>
            <DialogPrimitive.Title>{title}</DialogPrimitive.Title>
            <DialogPrimitive.Close asChild>
              <UIButton variant="ghost" type="button" aria-label="关闭" disabled={closeDisabled}><X size={20} aria-hidden="true" /></UIButton>
            </DialogPrimitive.Close>
          </header>
          {children}
        </DialogPrimitive.Content>
      </DialogPrimitive.Portal>
    </DialogPrimitive.Root>
  );
}

export function ConfirmDialog({ title, confirmLabel, onConfirm, close, children, disabled, destructive = true }: {
  title: string;
  confirmLabel: string;
  onConfirm: () => Promise<unknown>;
  close: () => void;
  children: React.ReactNode;
  disabled?: boolean;
  destructive?: boolean;
}) {
  const [busy, setBusy] = React.useState(false);
  const [error, setError] = React.useState("");
  async function submit() {
    setBusy(true);
    setError("");
    try {
      await onConfirm();
      close();
    } catch (error) {
      setError((error as Error).message);
    } finally {
      setBusy(false);
    }
  }
  return (
    <Dialog title={title} close={close} closeDisabled={busy}>
      {children}
      {error && <p className="form-error" role="alert">{error}</p>}
      <div className="form-footer">
        <Button type="button" variant="outline" disabled={busy} onClick={close}>取消</Button>
        <Button type="button" className={destructive ? "destructive" : "primary"} busy={busy} disabled={disabled} onClick={submit}>
          {confirmLabel}
        </Button>
      </div>
    </Dialog>
  );
}
