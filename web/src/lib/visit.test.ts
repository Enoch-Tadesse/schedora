import { describe, expect, it } from "vitest";

import { canJoin, pickServices, serviceFields, staffForAll } from "./visit";

const service = (id: string, staff: string[], policy = "pol_1") => ({ id, eligible_staff_ids: staff, policy_version_id: policy });
const cut = service("cut", ["hana", "dawit"]);
const shave = service("shave", ["dawit", "sara"]);
const colour = service("colour", ["hana"]);
const strict = service("strict", ["dawit"], "pol_2");
const all = [cut, shave, colour, strict];

describe("several services in one visit", () => {
  it("leaves the staff who do them all", () => {
    expect(staffForAll(all, ["cut"])).toEqual(["hana", "dawit"]);
    expect(staffForAll(all, ["cut", "shave"])).toEqual(["dawit"]);
    expect(staffForAll(all, ["shave", "colour"])).toEqual([]);
    expect(staffForAll(all, ["cut", "gone"])).toEqual([]);
    expect(staffForAll(undefined, ["cut"])).toEqual([]);
  });

  it("joins services on one policy that one person does, up to five", () => {
    expect(canJoin([], strict)).toBe(true);
    expect(canJoin([cut], shave)).toBe(true);
    expect(canJoin([cut], strict)).toBe(false);
    expect(canJoin([cut, shave], colour)).toBe(false);
    const many = ["1", "2", "3", "4", "5"].map((id) => service(id, ["hana"]));
    expect(canJoin(many.slice(0, 4), service("5", ["hana"]))).toBe(true);
    expect(canJoin(many, service("6", ["hana"]))).toBe(false);
  });

  it("keeps the order and drops what an old link can't have", () => {
    expect(pickServices(all, ["shave", "gone", "cut", "shave", "strict"])).toEqual([shave, cut]);
  });

  it("names the first service apart from the added ones", () => {
    expect(serviceFields(["cut"])).toEqual({ service_id: "cut" });
    expect(serviceFields(["cut", "shave"])).toEqual({ service_id: "cut", added_service_ids: ["shave"] });
  });
});
