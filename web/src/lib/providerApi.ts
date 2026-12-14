// Provider setup API (TSP §4.12, §4.13, §4.16): the business, its team,
// staff calendars, services, options and policy versions.

import type { components } from "../api/schema";
import { apiRequest } from "./api";

type Schemas = components["schemas"];
export type Provider = Schemas["Provider"];
export type LatLng = Schemas["LatLng"];
export type CreateProviderRequest = Schemas["CreateProviderRequest"];
export type UpdateProviderRequest = Schemas["UpdateProviderRequest"];
export type Member = Schemas["Member"];
export type MemberInvite = Schemas["MemberInvite"];
export type MemberInviteCreated = Schemas["MemberInviteCreated"];
export type CreateMemberInviteRequest = Schemas["CreateMemberInviteRequest"];
export type Staff = Schemas["Staff"];
export type Service = Schemas["Service"];
export type ServiceOption = Schemas["ServiceOption"];
export type CreateServiceRequest = Schemas["CreateServiceRequest"];
export type UpdateServiceRequest = Schemas["UpdateServiceRequest"];
export type ServiceOptionRequest = Schemas["CreateServiceOptionRequest"];
export type PolicyVersion = Schemas["PolicyVersion"];
export type PoliciesPage = Schemas["PoliciesPageData"];
export type CreatePolicyRequest = Schemas["CreatePolicyRequest"];
export type Membership = Schemas["Membership"];

const enc = encodeURIComponent;
const base = (providerId: string) => `/v1/providers/${enc(providerId)}`;

type Empty = Record<string, never>;

export const providerApi = {
  create: (body: CreateProviderRequest) => apiRequest<Provider>("/v1/providers", { method: "POST", body }),
  get: (providerId: string) => apiRequest<Provider>(base(providerId)),
  update: (providerId: string, body: UpdateProviderRequest) =>
    apiRequest<Provider>(base(providerId), { method: "PATCH", body }),
  setDefaultPolicy: (providerId: string, policyVersionId: string) =>
    apiRequest<Provider>(`${base(providerId)}/default-policy`, {
      method: "PUT",
      body: { policy_version_id: policyVersionId },
    }),

  listMembers: (providerId: string) => apiRequest<{ items: Member[] }>(`${base(providerId)}/members`),
  removeMember: (providerId: string, membershipId: string) =>
    apiRequest<Empty>(`${base(providerId)}/members/${enc(membershipId)}`, { method: "DELETE" }),
  createInvite: (providerId: string, body: CreateMemberInviteRequest) =>
    apiRequest<MemberInviteCreated>(`${base(providerId)}/member-invites`, { method: "POST", body }),
  getInvite: (token: string) => apiRequest<MemberInvite>(`/v1/member-invites/${enc(token)}`),
  acceptInvite: (token: string) =>
    apiRequest<Membership>(`/v1/member-invites/${enc(token)}/accept`, { method: "POST" }),

  listStaff: (providerId: string) => apiRequest<{ items: Staff[] }>(`${base(providerId)}/staff`),
  createStaff: (providerId: string, displayName: string) =>
    apiRequest<Staff>(`${base(providerId)}/staff`, { method: "POST", body: { display_name: displayName } }),
  updateStaff: (providerId: string, staffId: string, displayName: string) =>
    apiRequest<Staff>(`${base(providerId)}/staff/${enc(staffId)}`, {
      method: "PATCH",
      body: { display_name: displayName },
    }),

  listServices: (providerId: string, includeDeleted = false) =>
    apiRequest<{ items: Service[] }>(
      `${base(providerId)}/services${includeDeleted ? "?include_deleted=true" : ""}`,
    ),
  createService: (providerId: string, body: CreateServiceRequest) =>
    apiRequest<Service>(`${base(providerId)}/services`, { method: "POST", body }),
  updateService: (providerId: string, serviceId: string, body: UpdateServiceRequest) =>
    apiRequest<Service>(`${base(providerId)}/services/${enc(serviceId)}`, { method: "PATCH", body }),
  deleteService: (providerId: string, serviceId: string) =>
    apiRequest<Empty>(`${base(providerId)}/services/${enc(serviceId)}`, { method: "DELETE" }),
  setServiceStaff: (providerId: string, serviceId: string, staffIds: string[]) =>
    apiRequest<Service>(`${base(providerId)}/services/${enc(serviceId)}/eligible-staff`, {
      method: "PUT",
      body: { staff_ids: staffIds },
    }),
  createOption: (providerId: string, serviceId: string, body: ServiceOptionRequest) =>
    apiRequest<ServiceOption>(`${base(providerId)}/services/${enc(serviceId)}/options`, { method: "POST", body }),
  updateOption: (providerId: string, serviceId: string, optionId: string, body: Partial<ServiceOptionRequest>) =>
    apiRequest<ServiceOption>(`${base(providerId)}/services/${enc(serviceId)}/options/${enc(optionId)}`, {
      method: "PATCH",
      body,
    }),
  deleteOption: (providerId: string, serviceId: string, optionId: string) =>
    apiRequest<Empty>(`${base(providerId)}/services/${enc(serviceId)}/options/${enc(optionId)}`, {
      method: "DELETE",
    }),

  listPolicies: (providerId: string, cursor?: string | null) =>
    apiRequest<PoliciesPage>(
      `${base(providerId)}/policies?limit=50${cursor ? `&cursor=${enc(cursor)}` : ""}`,
    ),
  createPolicy: (providerId: string, body: CreatePolicyRequest) =>
    apiRequest<PolicyVersion>(`${base(providerId)}/policies`, { method: "POST", body }),
};
