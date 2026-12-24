/// <reference types="vite/client" />
interface ImportMetaEnv {
  /** Where the dashboard API lives, if not the app's own origin. */
  readonly VITE_API_URL?: string;
  /** The public API address shown in code samples. */
  readonly VITE_PUBLIC_API_URL?: string;
}
