import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { messages } from "../../lib/messages";
import { apiError, json, ok, renderApp, stubFetch, type FetchHandler } from "../../test/harness";
import "../../test/pages";

vi.mock("../../sw/register", () => ({ registerServiceWorker: vi.fn(), applyServiceWorkerUpdate: vi.fn() }));
afterEach(() => vi.unstubAllGlobals());

const APPLICATION = "/v1/providers/prv_1/application";
const application = (change: Record<string, unknown> = {}) => ({
  id: "pap_1",
  status: "submitted",
  reason: null,
  missing_items: [],
  submitted_at: "2026-06-01T09:00:00Z",
  decided_at: null,
  ...change,
});

function open(path: string, handlers: Record<string, FetchHandler>, { role = "owner", status = "applied" } = {}) {
  const mock = stubFetch({
    "/v1/me": () => ok({ id: "usr_1", display_name: "Abebe", platform_role: "customer", identities: [] }),
    "/v1/me/memberships": () =>
      ok({ items: [{ id: "mbr_1", provider: { id: "prv_1", slug: "selam", name: "Selam Salon", status }, role, staff_id: null }] }),
    ...handlers,
  });
  renderApp(path);
  return mock;
}

const chooseFile = (name = "licence.pdf") =>
  fireEvent.change(document.querySelector('input[type="file"]') as HTMLInputElement, {
    target: { files: [new File(["x"], name, { type: "application/pdf" })] },
  });

describe("application (PRV-02)", () => {
  it("needs a document and a sensible rate, then goes under review", async () => {
    const sent: unknown[] = [];
    const purposes: unknown[] = [];
    open("/business/application", {
      [APPLICATION]: (init) => {
        if (init?.method === "POST") {
          sent.push(JSON.parse(String(init.body)));
          return json(202, { success: true, data: application() });
        }
        return apiError(404, "NOT_FOUND", "not found");
      },
      "/v1/attachments": (init) => {
        purposes.push((init?.body as FormData).get("purpose"));
        return ok({ id: "att_1", content_type: "application/pdf", size_bytes: 1 });
      },
    });
    expect(await screen.findByText(messages.notSubmitted)).toBeInTheDocument();
    fireEvent.change(screen.getByLabelText(messages.noShowRate), { target: { value: "120" } });
    fireEvent.click(screen.getByRole("button", { name: messages.sendApplication }));
    expect(screen.getByText(messages.documentNeeded)).toBeInTheDocument();
    expect(screen.getByText(messages.noShowRateRange)).toBeInTheDocument();
    expect(sent).toHaveLength(0);

    chooseFile();
    expect(await screen.findByText("licence.pdf")).toBeInTheDocument();
    fireEvent.change(screen.getByLabelText(messages.noShowRate), { target: { value: "20" } });
    fireEvent.click(screen.getByRole("button", { name: messages.sendApplication }));
    expect(await screen.findByText(messages.underReviewStatus)).toBeInTheDocument();
    expect(purposes).toEqual(["verification_document"]);
    expect(sent).toEqual([{ document_attachment_ids: ["att_1"], baseline_no_show_rate: 20 }]);
    expect(screen.queryByRole("button", { name: messages.sendApplication })).not.toBeInTheDocument();
  });

  it("shows what is missing after a rejection and lets the owner send it again", async () => {
    open("/business/application", {
      [APPLICATION]: (init) =>
        init?.method === "POST"
          ? apiError(409, "APPLICATION_PENDING", "pending")
          : ok(application({ status: "rejected", reason: "The licence is blurred", missing_items: ["Owner ID"], decided_at: "2026-06-02T09:00:00Z" })),
      "/v1/attachments": () => ok({ id: "att_1", content_type: "application/pdf", size_bytes: 1 }),
    });
    expect(await screen.findByText("The licence is blurred")).toBeInTheDocument();
    expect(screen.getByText("Owner ID")).toBeInTheDocument();
    chooseFile();
    await screen.findByText("licence.pdf");
    fireEvent.click(screen.getByRole("button", { name: messages.sendAgain }));
    expect(await screen.findByText(messages.applicationPending)).toBeInTheDocument();
  });

  it("is read-only once approved", async () => {
    open("/business/application", { [APPLICATION]: () => ok(application({ status: "approved", decided_at: "2026-06-02T09:00:00Z" })) }, { status: "verified" });
    expect(await screen.findByText(/^Approved .*2 Jun.* Customers can find and book you\.$/)).toBeInTheDocument();
    expect(document.querySelector('input[type="file"]')).toBeNull();
  });

  it("is not there for receptionists", async () => {
    open("/business/application", {}, { role: "receptionist" });
    expect(await screen.findByRole("heading", { name: messages.notFound })).toBeInTheDocument();
  });
});

describe("setup checklist (PRV-03)", () => {
  const setup = (done: boolean) => () =>
    ok({ items: ["two_step", "hours", "services", "booking_link"].map((key) => ({ key, done: done || key === "two_step" })) });

  it("links every open step and counts the finished ones", async () => {
    open("/business/setup", { "/v1/providers/prv_1/setup-checklist": setup(false), [APPLICATION]: () => ok(application()) });
    expect(await screen.findByText("1 of 5 done")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: messages.stepHours })).toHaveAttribute("href", "/business/schedules");
    const row = screen.getByRole("link", { name: messages.application }).closest("li") as HTMLElement;
    expect(within(row).getByText(messages.underReviewStatus)).toBeInTheDocument();
    expect(screen.queryByText(messages.setupReady)).not.toBeInTheDocument();
  });

  it("says so when everything is done and approved", async () => {
    open("/business/setup", { "/v1/providers/prv_1/setup-checklist": setup(true), [APPLICATION]: () => ok(application({ status: "approved" })) }, { status: "verified" });
    expect(await screen.findByText(messages.setupReady)).toBeInTheDocument();
    expect(screen.getByRole("link", { name: messages.openCalendar })).toHaveAttribute("href", "/business/calendar");
  });
});

describe("booking link (PRV-39)", () => {
  const link = { "/v1/providers/prv_1/booking-link": () => ok({ url: "https://schedora.test/p/selam", qr_png_url: "/qr/selam.png" }) };

  it("offers the link, its code and a preview", async () => {
    const writeText = vi.fn(async () => undefined);
    Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText } });
    open("/business/link", link, { role: "receptionist", status: "verified" });
    expect(await screen.findByLabelText(messages.link)).toHaveValue("https://schedora.test/p/selam");
    expect(screen.getByRole("img", { name: "QR code for Selam Salon" })).toHaveAttribute("src", "/qr/selam.png");
    expect(screen.getByRole("link", { name: messages.downloadQr })).toHaveAttribute("href", "/qr/selam.png?size=1024");
    expect(screen.getByRole("link", { name: messages.seePage })).toHaveAttribute("href", "/p/selam");
    fireEvent.click(screen.getByRole("button", { name: messages.copy }));
    await waitFor(() => expect(writeText).toHaveBeenCalledWith("https://schedora.test/p/selam"));
    expect(await screen.findByText(messages.copied)).toBeInTheDocument();
  });

  it("waits for approval before showing the code", async () => {
    open("/business/link", link);
    expect(await screen.findByText(messages.bookingLinkWaiting)).toBeInTheDocument();
    await screen.findByLabelText(messages.link);
    expect(screen.queryByRole("img")).not.toBeInTheDocument();
  });
});
