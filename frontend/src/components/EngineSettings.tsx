import { useEffect, useRef, useState } from 'react';
import { Button } from './Button';
import { Icon } from './Icon';
import {
  buildDefaultEngineUrl,
  engineUrl,
  forgetEngine,
  isEngineUrlOverridden,
  resetEngineUrl,
  setEngineUrl,
} from '../lib/engine-url';

/**
 * Points the client at a different engine.
 *
 * This exists for one deployment shape: the frontend on a CDN, the engine on a
 * laptop behind a Cloudflare quick tunnel. Those tunnels hand out a new random
 * hostname on every restart, and without somewhere to paste it the only way to
 * follow the change is to rebuild and redeploy the frontend.
 *
 * A named tunnel with a stable hostname makes this dialog unnecessary — which is
 * why it is tucked behind the connection error rather than given a nav entry.
 */
export function EngineSettings({
  open,
  onClose,
  onSaved,
  onDisconnect,
}: {
  open: boolean;
  onClose: () => void;
  onSaved: () => void;
  /** Clears the stored engine and returns to the connect screen. */
  onDisconnect: () => void;
}) {
  const [value, setValue] = useState('');
  const [error, setError] = useState<string | null>(null);
  const [confirmingDisconnect, setConfirmingDisconnect] = useState(false);
  const inputRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    if (!open) return;
    setValue(engineUrl());
    setError(null);
    setConfirmingDisconnect(false);
    // Focusing the field is the whole interaction — the user arrived here to
    // paste something.
    const timer = window.setTimeout(() => inputRef.current?.select(), 50);

    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose();
    };
    document.addEventListener('keydown', onKey);
    return () => {
      window.clearTimeout(timer);
      document.removeEventListener('keydown', onKey);
    };
  }, [open, onClose]);

  if (!open) return null;

  const save = () => {
    if (!setEngineUrl(value)) {
      setError('That needs to be a full address, starting with http:// or https://.');
      return;
    }
    onSaved();
    onClose();
  };

  const reset = () => {
    resetEngineUrl();
    setValue(buildDefaultEngineUrl());
    onSaved();
    onClose();
  };

  return (
    <div className="fixed inset-0 z-50 flex items-end justify-center sm:items-center">
      <button
        type="button"
        aria-label="Close"
        onClick={onClose}
        className="absolute inset-0 bg-violet-900/20 backdrop-blur-[2px]"
      />

      <div
        role="dialog"
        aria-modal="true"
        aria-labelledby="engine-settings-title"
        className="glass-lg pb-safe relative w-full max-w-md rounded-t-[22px] p-5
                   motion-safe:animate-sheet-enter sm:rounded-[22px]"
      >
        <div className="flex items-start justify-between gap-3">
          <div>
            <h2 id="engine-settings-title" className="text-[18px] font-medium text-violet-900">
              Engine address
            </h2>
            <p className="mt-1 text-[13px] text-violet-600">
              Where this page looks for the recognition engine.
            </p>
          </div>
          <button
            type="button"
            onClick={onClose}
            aria-label="Close"
            className="grid size-11 shrink-0 place-items-center rounded-md text-violet-600 sm:size-9"
          >
            <Icon name="close" size={18} />
          </button>
        </div>

        <label htmlFor="engine-url" className="sr-only">
          Engine address
        </label>
        <input
          id="engine-url"
          ref={inputRef}
          value={value}
          onChange={(e) => {
            setValue(e.target.value);
            setError(null);
          }}
          onKeyDown={(e) => {
            if (e.key === 'Enter') save();
          }}
          type="url"
          inputMode="url"
          autoCapitalize="off"
          autoCorrect="off"
          spellCheck={false}
          placeholder="https://something.trycloudflare.com"
          aria-invalid={error !== null}
          className="mt-4 w-full rounded-md border border-[rgba(124,58,237,0.25)] bg-white/80
                     px-3 py-2.5 font-mono text-[13px] text-violet-900
                     placeholder:text-violet-300"
        />

        {error && (
          <p role="alert" className="mt-2 text-[12px] text-[#B91C1C]">
            {error}
          </p>
        )}

        <p className="mt-3 text-[12px] leading-relaxed text-violet-600">
          Running the engine on your own machine behind a tunnel? Paste the tunnel
          address here. You can also open this page with{' '}
          <code className="font-mono text-violet-700">?engine=…</code> and it will be
          remembered.
        </p>

        <div className="mt-4 flex items-center gap-2">
          <Button className="flex-1" onClick={save}>
            <Icon name="check" size={16} />
            Save
          </Button>
          {isEngineUrlOverridden() && (
            <Button variant="ghost" onClick={reset}>
              <Icon name="restart" size={15} />
              Reset
            </Button>
          )}
        </div>

        <div className="mt-4 border-t border-violet-600/12 pt-3">
          {confirmingDisconnect ? (
            <div className="space-y-2">
              <p className="text-[12px] text-violet-600">
                This forgets the address and the access key on this device. Your
                history stays.
              </p>
              <div className="flex items-center gap-2">
                <Button
                  variant="danger"
                  size="sm"
                  onClick={() => {
                    forgetEngine();
                    onDisconnect();
                    onClose();
                  }}
                >
                  Disconnect
                </Button>
                <Button
                  variant="ghost"
                  size="sm"
                  onClick={() => setConfirmingDisconnect(false)}
                >
                  Cancel
                </Button>
              </div>
            </div>
          ) : (
            <button
              type="button"
              onClick={() => setConfirmingDisconnect(true)}
              className="text-[12px] font-medium text-violet-600 underline underline-offset-2"
            >
              Disconnect this device
            </button>
          )}
        </div>
      </div>
    </div>
  );
}
