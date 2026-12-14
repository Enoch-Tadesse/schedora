// User-facing system text (UFS §2, NFR-018). Sentence case, no exclamation
// marks; the schedora/message-catalog lint rule enforces both on this file.
// Placeholders use {name} and are filled with fillMessage.

export const messages = {
  // GLB-01 App menu
  menu: "Menu",
  closeMenu: "Close menu",
  appMenu: "App menu",
  signIn: "Sign in",
  signOut: "Sign out",
  signedOut: "Signed out",
  guest: "Guest",
  areaLabel: "Area",
  areaCustomer: "Customer",
  areaProvider: "Provider",
  areaAdmin: "Admin",
  businessLabel: "Business",
  couldNotLoadBusinesses: "Could not load businesses",
  registerBusiness: "Register your business",
  lowBandwidth: "Low-bandwidth mode",
  lowBandwidthHint: "No images or maps, shorter lists",
  skipToContent: "Skip to content",
  lostBusinessAccess: "You no longer have access to that business",

  // GLB-02 Top message
  view: "View",

  // GLB-03 Offline banner
  offline: "You're offline. Showing the last loaded information. Changes are turned off.",
  offlineLastLoaded: "Last loaded {time}",
  offlineNeverLoaded: "Nothing has loaded yet on this device.",

  // GLB-04 Incident banner
  incidentPenalty: "Late cancellations and missed appointments in this period carry no penalty.",
  incidentMore: "and {count} more",
  dismiss: "Dismiss",

  // GLB-05 Update
  updateAvailable: "Update available",
  updateAvailableHint: "A new version of Schedora is ready.",
  updateRequired: "A new version of Schedora is available.",
  updateRequiredHint: "This version can no longer be used. Update to continue.",
  update: "Update",
  updating: "Updating",

  // GLB-06 Not found
  notFound: "We couldn't find that page.",
  notFoundHint: "The address may be mistyped, or the page may have moved.",
  goHome: "Go home",

  // GLB-07 Something went wrong
  serverError: "Something went wrong on our side.",
  serverErrorHint: "Your information is safe. Try again in a moment.",
  retry: "Retry",
  requestId: "Request ID for support",

  // UFS §2.2 and §2.3 outcomes
  itemGone: "This item is no longer available",
  rateLimited: "Too many attempts. Try again in {seconds} seconds.",
  writeFailed: "Something went wrong. Check before trying again.",
  bookingChanged: "This booking changed",
  refresh: "Refresh",
  sessionRevoked: "You were signed out. Sign in again.",
  noConnection: "Could not reach Schedora. Check your connection and try again.",
  timedOut: "This is taking too long. Check your connection before trying again.",
  writesOffline: "You're offline, so changes are turned off.",
  loading: "Loading",

  // Low-bandwidth images
  imageHidden: "Image hidden in low-bandwidth mode",

  // Forms
  fixErrors: "Check the highlighted fields.",

  // Provider setup (S04)
  saved: "Saved",
  created: "Created",
  deleted: "Deleted",
  removed: "Removed",
  copied: "Copied",
  copyFailed: "Could not copy. Select the link and copy it yourself.",
  cancel: "Cancel",
  close: "Close",
  slugTaken: "This link name is taken",
  locationNeeded: "Set the business location",
  locationUnavailable: "Could not read your location. Enter the coordinates instead.",
  locationDenied: "Location access is off. Enter the coordinates instead.",
  businessCreated: "Business created. Set up two-step verification to manage it.",
  servicesEmpty: "Add your first service.",
  policiesEmpty: "Create a policy to take bookings.",
  policyNote: "Changes apply to new bookings only.",
  serviceNote: "Changing the duration or options never changes existing bookings.",
  reasonNoStaff: "No staff",
  reasonNoPolicy: "No policy",
  reasonNeedsPaymentInstructions: "Needs payment instructions",
  reasonDeleted: "Deleted",
  defaultMade: "Default policy changed",
  inviteInvalid: "This invite is not valid or has expired.",
  inviteJoined: "You joined {name}",
  lastOwner: "Add another owner first",
  futureBookingsExist: "Reassign their bookings first",
  staffCalendarStays: "Their calendar stays for a replacement. To remove the calendar too, remove it from their staff page.",
  regionReadOnly: "Contact Schedora to change",
  staffRequired: "Choose a staff calendar for the staff role",

  // Planned screens
  plannedScreen: "{name} is not available yet.",
  plannedScreenHint: "This part of Schedora is still being built.",
} as const satisfies Record<string, string>;

export type MessageKey = keyof typeof messages;

/** Fills {placeholders} in a catalog message. */
export function fillMessage(template: string, values: Record<string, string | number>): string {
  return template.replace(/\{(\w+)\}/g, (match, name: string) =>
    name in values ? String(values[name]) : match,
  );
}
