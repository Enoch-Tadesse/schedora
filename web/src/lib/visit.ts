// Several services in one visit: one staff member does them all, one after the
// other, on one policy.

interface Offered {
  id: string;
  eligible_staff_ids: string[];
  policy_version_id?: string | null;
}

export const MAX_SERVICES = 5;

/** The staff who do every one of the services; nobody if one is no longer offered. */
export function staffForAll(offered: Offered[] | undefined, ids: string[]): string[] {
  const lists = ids.map((id) => offered?.find((s) => s.id === id)?.eligible_staff_ids ?? []);
  return (lists[0] ?? []).filter((staffId) => lists.every((list) => list.includes(staffId)));
}

/** Whether a service can join those already chosen. */
export function canJoin(chosen: Offered[], candidate: Offered): boolean {
  const first = chosen[0];
  if (!first) {
    return true;
  }
  const all = [...chosen, candidate];
  return (
    all.length <= MAX_SERVICES &&
    (candidate.policy_version_id ?? null) === (first.policy_version_id ?? null) &&
    staffForAll(all, all.map((s) => s.id)).length > 0
  );
}

/** The chosen services in their order, without unknown ones and ones that can't join. */
export function pickServices<S extends Offered>(offered: S[], ids: string[]): S[] {
  const chosen: S[] = [];
  for (const id of ids) {
    const service = offered.find((s) => s.id === id);
    if (service && !chosen.includes(service) && canJoin(chosen, service)) {
      chosen.push(service);
    }
  }
  return chosen;
}

/** The request fields that name the services. */
export function serviceFields(ids: string[]): { service_id: string; added_service_ids?: string[] } {
  const [first = "", ...added] = ids;
  return added.length > 0 ? { service_id: first, added_service_ids: added } : { service_id: first };
}
