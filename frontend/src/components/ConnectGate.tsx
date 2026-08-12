import { useEffect, useState } from 'react';
import { Button } from './Button';
import { Icon } from './Icon';
import {
  buildDefaultEngineUrl,
  engineKey,
  engineUrl,
  hasEngineKey,
  isValidEngineUrl,
  setEngineKey,
  setEngineUrl,
} from '../lib/engine-url';

/**
 * The handshake. Nothing else renders until the engine has answered once.
 *
 * The app is useless without a backend — every screen behind this one is either
 * a control that calls the engine or a readout of something the engine computed.
 * Rendering the full interface over a dead connection means every button is a
 * trap, so the gate holds until there is something behind it.
 *
 * It only guards the *first* connection. Once the engine has answered, a later
 * blip degrades to the error banner instead of throwing the user back here —
 * yanking the interface away mid-use over a dropped packet would be worse than
 * the failure it is reporting.
 */
export function ConnectGate({
  checking,
  error,
  onConnect,
  onOpenTheme,
}: {
  checking: boolean;
  error: string | null;
  onConnect: () => void;
  onOpenTheme: () => void;
}) {
  const [url, setUrl] = useState(engineUrl());
  const [key, setKey] = useState(engineKey());
  const [showKey, setShowKey] = useState(false);
  const [invalid, setInvalid] = useState<string | null>(null);
  const [attempted, setAttempted] = useState(false);

  // Keep the field in step when the address arrives from ?engine= rather than
  // from typing.
  useEffect(() => setUrl(engineUrl()), []);

  const connect = () => {
    if (!isValidEngineUrl(url)) {
      setInvalid('That needs to be a full address, starting with http:// or https://.');
      return;
    }
    setInvalid(null);
    setEngineUrl(url);
    setEngineKey(key);
    setAttempted(true);
    onConnect();
  };

  const isDefault = url === buildDefaultEngineUrl();

  return (
    <div className="page-wash flex min-h-dvh flex-col items-center justify-center px-5 py-10">
      <div className="glass-lg w-full max-w-md rounded-[22px] p-6 motion-safe:animate-sheet-enter">
        <div className="flex items-center gap-3">
          <span className="grad-brand grid size-10 shrink-0 place-items-center rounded-lg text-white">
            <Icon name="wave" size={20} />
          </span>
          <div>
            <h1 className="text-[23px] font-semibold tracking-[-0.015em] text-brand-900">
              Engine
            </h1>
            <p className="text-[13px] text-brand-600">Connect to a recognition engine</p>
          </div>
        </div>

        <p className="mt-4 text-[13px] leading-relaxed text-brand-600">
          This page is the interface. The engine that does the listening runs
          separately — on your own machine, or wherever you have pointed it.
        </p>

        <div className="mt-5 space-y-3">
          <div>
            <label
              htmlFor="gate-url"
              className="text-[11px] font-medium tracking-[0.02em] text-brand-600"
            >
              Engine address
            </label>
            <input
              id="gate-url"
              value={url}
              onChange={(e) => {
                setUrl(e.target.value);
                setInvalid(null);
              }}
              onKeyDown={(e) => e.key === 'Enter' && connect()}
              type="url"
              inputMode="url"
              autoCapitalize="off"
              autoCorrect="off"
              spellCheck={false}
              autoComplete="url"
              placeholder="https://something.trycloudflare.com"
              aria-invalid={invalid !== null}
              aria-describedby={invalid ? 'gate-url-error' : undefined}
              className="mt-1 w-full rounded-md border border-brand-600/25 bg-white/80
                         px-3 py-2.5 font-mono text-[13px] text-brand-900
                         placeholder:text-brand-300"
            />
            {isDefault && (
              <p className="mt-1 text-[11px] text-brand-400">
                Using the built-in default. Change it if the engine is somewhere else.
              </p>
            )}
          </div>

          <div>
            <label
              htmlFor="gate-key"
              className="text-[11px] font-medium tracking-[0.02em] text-brand-600"
            >
              Access key
              <span className="ml-1 font-normal text-brand-400">
                — leave blank if the engine has none
              </span>
            </label>
            <div className="relative mt-1">
              <input
                id="gate-key"
                value={key}
                onChange={(e) => setKey(e.target.value)}
                onKeyDown={(e) => e.key === 'Enter' && connect()}
                // Typed on a phone, so the keyboard must not "helpfully" mangle it.
                type={showKey ? 'text' : 'password'}
                autoCapitalize="off"
                autoCorrect="off"
                spellCheck={false}
                autoComplete="current-password"
                placeholder="••••••••"
                className="w-full rounded-md border border-brand-600/25 bg-white/80
                           py-2.5 pr-20 pl-3 font-mono text-[13px] text-brand-900
                           placeholder:text-brand-300"
              />
              <button
                type="button"
                onClick={() => setShowKey((s) => !s)}
                className="absolute inset-y-0 right-0 px-3 text-[12px] font-medium text-brand-600"
              >
                {showKey ? 'Hide' : 'Show'}
              </button>
            </div>
          </div>
        </div>

        {invalid && (
          <p id="gate-url-error" role="alert" className="mt-3 text-[12px] text-[#B91C1C]">
            {invalid}
          </p>
        )}

        {/* Only after an attempt: showing a connection failure before the user has
            asked to connect reads as though something is already broken. */}
        {attempted && error && !checking && !invalid && (
          <div
            role="alert"
            className="mt-3 border-l-[3px] border-[var(--color-bad)] bg-[rgba(239,68,68,0.12)] px-3 py-2"
          >
            <p className="text-[12px] leading-snug text-[#B91C1C]">{error}</p>
          </div>
        )}

        <Button className="mt-5 w-full" size="lg" onClick={connect}>
          {checking ? (
            'Connecting…'
          ) : (
            <>
              <Icon name="wave" size={16} />
              Connect
            </>
          )}
        </Button>

        {attempted && error && !checking && (
          <details className="mt-4 text-[12px] text-brand-600">
            <summary className="cursor-pointer font-medium">Not connecting?</summary>
            <ul className="mt-2 list-disc space-y-1 pl-4 leading-relaxed">
              <li>Check the engine is running — locally that is <code className="font-mono">./start.sh</code>.</li>
              <li>
                If it is on another machine, it needs to be reachable from this
                browser, not just from the machine running it.
              </li>
              <li>
                Serving this page over https? The engine has to be https too — a
                secure page cannot call a plain http address.
              </li>
              <li>
                Working in a terminal but not here usually means the engine is not
                allowing this site's origin.
              </li>
            </ul>
          </details>
        )}
      </div>

      <div className="mt-5 flex flex-col items-center gap-3">
        <p className="text-center text-[11px] text-brand-400">
          {hasEngineKey()
            ? 'A key is stored on this device.'
            : 'No key stored on this device.'}
        </p>
        <button
          type="button"
          onClick={onOpenTheme}
          className="flex items-center gap-2 rounded-full px-3 py-2 text-[12px] font-medium text-brand-600"
        >
          <span className="flex items-center">
            <span className="size-3 rounded-full border border-white/70 bg-brand-400" />
            <span className="-ml-1 size-3 rounded-full border border-white/70 bg-brand-700" />
            <span className="-ml-1 size-3 rounded-full border border-white/70 bg-signal-500" />
          </span>
          Change colours
        </button>
      </div>
    </div>
  );
}
