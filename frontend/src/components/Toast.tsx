import { useEffect } from 'react';
import { Icon } from './Icon';

export interface ToastMessage {
  id: string;
  text: string;
  tone?: 'neutral' | 'success' | 'danger';
}

/**
 * Bottom-anchored rather than bottom-right: on a phone the bottom-right corner
 * is the hardest place on the screen to reach and the easiest to cover with a
 * thumb.
 */
export function Toast({
  message,
  onDismiss,
}: {
  message: ToastMessage;
  onDismiss: (id: string) => void;
}) {
  useEffect(() => {
    const timer = window.setTimeout(() => onDismiss(message.id), 4000);
    return () => window.clearTimeout(timer);
  }, [message.id, onDismiss]);

  return (
    <div
      // polite, not assertive: a download confirmation should never interrupt a
      // screen reader mid-sentence.
      role="status"
      aria-live="polite"
      className="glass-lg pointer-events-auto flex items-center gap-2.5 rounded-xl px-4 py-3
                 motion-safe:animate-sheet-enter"
    >
      {message.tone === 'success' && (
        <Icon name="check" size={16} className="text-[#047857]" />
      )}
      {message.tone === 'danger' && (
        <Icon name="alert" size={16} className="text-[#B91C1C]" />
      )}
      <p className="text-[13px] text-violet-900">{message.text}</p>
      <button
        type="button"
        onClick={() => onDismiss(message.id)}
        aria-label="Dismiss"
        className="ml-1 grid size-6 place-items-center rounded text-violet-400"
      >
        <Icon name="close" size={14} />
      </button>
    </div>
  );
}

export function ToastStack({
  messages,
  onDismiss,
}: {
  messages: ToastMessage[];
  onDismiss: (id: string) => void;
}) {
  return (
    <div className="pb-safe pointer-events-none fixed inset-x-0 bottom-0 z-50 flex flex-col items-center gap-2 p-4">
      {messages.map((m) => (
        <Toast key={m.id} message={m} onDismiss={onDismiss} />
      ))}
    </div>
  );
}
