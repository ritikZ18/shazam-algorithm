/// <reference types="vite/client" />

interface ImportMetaEnv {
  readonly VITE_ENGINE_URL?: string;
  /** Compiled into the bundle and publicly readable — see frontend/.env.example. */
  readonly VITE_ENGINE_KEY?: string;
}

interface ImportMeta {
  readonly env: ImportMetaEnv;
}
