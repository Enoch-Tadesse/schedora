// Lucide line icons under the names this app uses. Decorative by default;
// pass a label when the icon carries meaning alone.

import {
  ArrowRight,
  BellOff,
  CalendarClock,
  CalendarDays,
  ChartColumn,
  Check,
  ChevronLeft,
  ChevronRight,
  CircleAlert,
  CircleCheck,
  ClipboardCheck,
  Clock,
  Download,
  FileText,
  Flag,
  Flower2,
  GraduationCap,
  History,
  House,
  Inbox,
  Info,
  Leaf,
  Link2,
  ListChecks,
  ListTodo,
  LocateFixed,
  LogIn,
  LogOut,
  MapPin,
  Menu,
  Navigation,
  Phone,
  Plus,
  RefreshCw,
  Scissors,
  ScrollText,
  Search,
  Settings,
  Shapes,
  ShieldCheck,
  SlidersHorizontal,
  Sparkles,
  Star,
  Stethoscope,
  Store,
  TriangleAlert,
  User,
  Users,
  Wallet,
  WifiOff,
  X,
  type LucideIcon,
} from "lucide-react";

const icons = {
  menu: Menu,
  close: X,
  home: House,
  calendar: CalendarDays,
  inbox: Inbox,
  user: User,
  family: Users,
  store: Store,
  shield: ShieldCheck,
  offline: WifiOff,
  alert: TriangleAlert,
  info: Info,
  check: CircleCheck,
  tick: Check,
  error: CircleAlert,
  refresh: RefreshCw,
  update: Download,
  clock: Clock,
  requests: ClipboardCheck,
  schedule: CalendarClock,
  services: Scissors,
  policy: ScrollText,
  team: Users,
  ledger: Wallet,
  chart: ChartColumn,
  star: Star,
  bellOff: BellOff,
  settings: Settings,
  link: Link2,
  history: History,
  checklist: ListChecks,
  file: FileText,
  queue: ListTodo,
  limits: SlidersHorizontal,
  flag: Flag,
  signOut: LogOut,
  signIn: LogIn,
  leaf: Leaf,
  plus: Plus,
  search: Search,
  pin: MapPin,
  locate: LocateFixed,
  phone: Phone,
  route: Navigation,
  previous: ChevronLeft,
  next: ChevronRight,
  arrow: ArrowRight,
  salon: Sparkles,
  barber: Scissors,
  clinic: Stethoscope,
  tutor: GraduationCap,
  spa: Flower2,
  other: Shapes,
} satisfies Record<string, LucideIcon>;

export type IconName = keyof typeof icons;

export interface IconProps {
  name: IconName;
  /** Accessible name; omit when nearby text already says what the icon means. */
  label?: string;
  className?: string;
}

export function Icon({ name, label, className }: IconProps) {
  const Shape = icons[name];
  return (
    <Shape
      className={className ? `icon ${className}` : "icon"}
      strokeWidth={1.9}
      role={label ? "img" : undefined}
      aria-label={label}
      aria-hidden={label ? undefined : true}
      focusable="false"
    />
  );
}
