// The version sent as X-App-Version on every request. The API answers 426
// when it is below platform_settings.min_client_version (GLB-05).
export const APP_VERSION: string = import.meta.env.VITE_APP_VERSION ?? "1.0.0";
