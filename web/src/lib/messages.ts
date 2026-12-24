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

  // Provider page (PUB-05, PUB-06)
  bookedInstantly: "Booked instantly",
  confirmsRequests: "The business confirms each request",
  notTakingBookings: "This business is not taking new bookings.",
  noServices: "This business has no bookable services yet.",
  noReviews: "No reviews yet.",
  allReviews: "All reviews",
  providerDidNotAttend: "Provider did not attend",
  loadMore: "Load more",

  // Booking flow (BKG-01 to BKG-03)
  serviceGone: "This service is no longer offered",
  serviceRequired: "Choose a service to continue.",
  anyStaff: "Any available staff",
  timeForConfirm: "Times shown leave the business enough time to confirm.",
  noTimes: "No times",
  noTimesInRange: "No times available in these days",
  nextDays: "Next 14 days",
  previousDays: "Previous 14 days",
  timeJustTaken: "That time was just taken. Choose another one.",
  timesFailed: "Could not load the times.",
  quoteFailed: "Could not check the price. Nothing was booked.",
  heldUntil: "Your booking is held until {deadline}.",
  replyBy: "The business will reply by {deadline}.",
  payDepositBy: "Pay the deposit by {deadline}.",
  cancelFreeUntil: "Free cancellation until {time}.",
  cancelNoPenalty: "You can cancel without a penalty.",
  cutoffPassed: "The free cancellation time for this appointment has passed.",
  lateDeposit: "If you cancel later, the business keeps your deposit.",
  lateStrike: "If you cancel later, a strike is added to your account.",
  lateDepositNow: "If you cancel now, the business keeps your deposit.",
  lateStrikeNow: "If you cancel now, a strike is added to your account.",
  woreda: "Woreda {number}",
  noReschedules: "This booking can't be rescheduled.",
  oneReschedule: "You can reschedule once.",
  manyReschedules: "You can reschedule {count} times.",
  slotTaken: "This time is no longer available",
  noticeTooShort: "That time is too soon for this business. Choose a later one.",
  beyondMaxAdvance: "That time is too far ahead for this business. Choose an earlier one.",
  outsideWorkingHours: "That time is outside working hours. Choose another one.",
  staffNotEligible: "That staff member doesn't do this service. Choose someone else.",
  serviceNotBookable: "This service can't be booked right now. Choose another one.",
  attendeeOverlap: "{attendee} already has an appointment at this time",
  viewThatBooking: "View that booking",
  chooseAnotherTime: "Choose another time",
  providerNotBookable: "This business is not taking bookings right now",
  backToBusiness: "Back to the business",
  pendingLimit: "You have too many requests waiting for an answer. Cancel one to book again.",
  capReached: "You have reached the booking limit.",
  capPerBusiness: "You can have {limit} upcoming bookings at this business at a time.",
  capPerDay: "You can book {limit} appointments on one day.",
  depositNeeded: "Your account needs a deposit for new bookings",
  seeDepositServices: "See services that take a deposit",
  underReview: "Your account is under review",
  openAccount: "Open account",
  phoneNeeded: "This business needs a phone number verified through Telegram",
  linkTelegram: "Link Telegram",
  myBookings: "My bookings",

  // BKG-04 to BKG-06
  resultConfirmed: "Booking confirmed",
  resultRequested: "Request sent",
  resultDeposit: "Waiting for your deposit",
  unknownOutcome: "We could not confirm your booking. Check My bookings before trying again.",
  checkMyBookings: "Check My bookings",
  tryAgain: "Try again",
  startAgain: "Start again",
  stillUnknown: "Still no answer. Check My bookings, or try again in a moment.",
  termsChanged: "The terms changed",
  termsChangedHint: "The business changed its terms after you opened this page. Nothing was booked.",
  continueNewTerms: "Continue with new terms",
  goBack: "Go back",

  // My bookings and booking detail
  noUpcoming: "No upcoming bookings",
  noPast: "No past bookings",
  findBusiness: "Find a business",

  // CUS-02 actions and CUS-04 Cancel booking
  bookAgain: "Book again",
  cancelBooking: "Cancel booking",
  keepBooking: "Keep booking",
  bookingCancelled: "Booking cancelled",
  requestsFixed: "Requests can't be rescheduled. Cancel and book again.",
  cancelRequestFree: "Cancelling a request is free.",
  cancelOnTime: "You are cancelling on time. There is no penalty.",
  cancelLate: "You are cancelling after the free cancellation time.",
  cancelLateNothing: "This business has no penalty for that.",
  cancelDepositKept: "The business keeps your deposit of {amount}.",
  cancelStrike: "A strike is added to your account.",
  cancelDepositBack: "Your deposit of {amount} is due back to you.",
  penaltyDelay: "This takes effect after 48 hours unless you dispute it.",
  acknowledge: "I understand and want to cancel",
  acknowledgeRequired: "Confirm that you understand to cancel.",
  reasonOptional: "Reason (optional)",
  alreadyEnded: "This booking has already ended or been cancelled",

  // PRV-08 Requests and PRV-12 Decline request
  noRequests: "No requests waiting.",
  answerBy: "Answer by {deadline}",
  approve: "Approve",
  decline: "Decline",
  declineTitle: "Decline request",
  declineReason: "Reason shown to the customer",
  declineDeposit: "A deposit the customer already paid becomes due back to them.",
  approved: "Approved",
  approvedDeposit: "Approved, waiting for deposit",
  declined: "Request declined",
  alreadyChanged: "This booking already changed",
  depositOwed: "Deposit of {amount} not paid yet",
  depositPaid: "Deposit of {amount} paid",

  // PRV-04 Calendar
  today: "Today",
  previousDay: "Previous day",
  nextDay: "Next day",
  previousWeek: "Previous week",
  nextWeek: "Next week",
  allStaff: "All staff",
  noBookings: "No bookings.",
  free: "Free",
  timeOff: "Time off",
  unavailable: "Unavailable",
  notWorking: "Not working",
  noStaff: "Add a staff calendar to see bookings here.",
  oneRequestWaiting: "1 request waiting",
  requestsWaiting: "{count} requests waiting",
  flagDeposit: "Deposit awaiting",
  flagReport: "Report open",
  flagUndelivered: "Reminder not delivered",
  flagUnreachable: "Can't receive reminders",
  flagAfterHours: "After hours",

  // PRV-05 Booking panel and PRV-13 Cancel booking
  bookedByCustomer: "The customer",
  bookedByDesk: "Front desk",
  call: "Call",
  verifiedNumber: "Verified through Telegram",
  generateClaimCode: "Generate claim code",
  providerCancelNote:
    "The customer sees your reason. A deposit they paid becomes due back to them, and cancelling lowers your reliability score.",

  // PRV-06 New walk-in or phone booking
  newBooking: "New booking",
  save: "Save",
  bookedBefore: "Booked here before",
  change: "Change",
  phoneExists: "Someone with this phone already exists at your business",
  usePerson: "Book for {name}",
  timeTaken: "That time is taken",
  personBusy: "This person already has an appointment at that time",
  reasonForAfterHours: "That time is outside working hours. Give a reason to book it anyway.",
  afterHoursReason: "Reason for booking outside working hours",
  booked: "Booked",
  discardBooking: "Discard this booking?",
  discard: "Discard",
  keepEditing: "Keep editing",

  // PRV-07 Claim code and CUS-18 Claim a walk-in profile
  claimCode: "Claim code",
  claimCodeHint: "Give this code to the customer. They enter it on their account page.",
  claimCodeExpires: "Expires in {time}",
  claimCodeExpired: "This code has expired.",
  newCode: "New code",
  done: "Done",
  claimProfile: "Claim a walk-in profile",
  claimProfileHint: "Ask the front desk for a code. It works for 10 minutes.",
  claim: "Claim",
  claimed: "Profile claimed",
  codeInvalid: "That code is not valid",
  claimOverlap: "You already have an appointment at the same time as one of this profile's bookings. Cancel one of them first.",

  // PRV-41 Calendar feed link
  feedLink: "Calendar feed link",
  getFeedLink: "Get calendar feed link",
  feedWarning: "A new link stops the old one.",
  feedPrivacy: "Sensitive services appear only as a private appointment. Phone numbers are never included.",
  feedOnce: "Copy the link now. It is shown only once.",
  createLink: "Create link",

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
