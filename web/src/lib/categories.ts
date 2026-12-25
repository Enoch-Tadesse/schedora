import type { IconName } from "../components/Icon";

/** Kinds of businesses (TSP §3.2); the server sends the same list to PUB-01. */
export const categoryLabels: Record<string, string> = {
  salon: "Salon",
  barber: "Barber",
  clinic: "Clinic",
  tutor: "Tutor",
  spa: "Spa",
  other: "Other",
};

const icons: Record<string, IconName> = { salon: "salon", barber: "barber", clinic: "clinic", tutor: "tutor", spa: "spa" };

export const categoryIcon = (category: string): IconName => icons[category] ?? "other";
