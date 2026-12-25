import { fireEvent, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { messages } from "../../lib/messages";
import type { Provider } from "../../lib/providerApi";
import { apiError, ok, renderScreen, stubFetch, type FetchHandler } from "../../test/harness";
import "../../test/pages";
import { PhotoSection } from "./PhotoSection";
import { providerKeys, useProvider } from "./business";

afterEach(() => {
  vi.unstubAllGlobals();
});

const provider = (photo: string | null) => ({ id: "prv_1", name: "Selam Salon", photo_url: photo }) as Provider;

function Host() {
  const { data } = useProvider("prv_1");
  return data ? <PhotoSection provider={data} /> : null;
}

function open(photo: string | null, handlers: Record<string, FetchHandler>) {
  const fetch = stubFetch({ "/v1/providers/prv_1": () => ok(provider(photo)), ...handlers });
  return { fetch, ...renderScreen(<Host />) };
}

const choose = async (file: File) => fireEvent.change(await screen.findByLabelText(messages.choosePhoto, { selector: "input" }), { target: { files: [file] } });
const picture = new File(["pixels"], "front.png", { type: "image/png" });

describe("PRV-38 photo", () => {
  it("uploads a picture for the business and shows it", async () => {
    let purpose: unknown;
    let linked: unknown;
    const { queryClient } = open(null, {
      "/v1/attachments": (init) => {
        purpose = (init?.body as FormData).get("purpose");
        return ok({ id: "att_1", content_type: "image/png", byte_size: 6 });
      },
      "/v1/providers/prv_1/photo": (init) => {
        linked = JSON.parse(String(init?.body));
        return ok(provider("/media/att_1"));
      },
    });
    await choose(picture);
    expect(await screen.findByRole("img", { name: messages.photo })).toHaveAttribute("src", "/media/att_1");
    expect(purpose).toBe("provider_photo");
    expect(linked).toEqual({ attachment_id: "att_1" });
    expect(queryClient.getQueryData<Provider>(providerKeys.provider("prv_1"))?.photo_url).toBe("/media/att_1");
  });

  it("says what is wrong with a file, and links nothing", async () => {
    const { fetch } = open(null, { "/v1/attachments": () => apiError(415, "UNSUPPORTED_MEDIA_TYPE", "Not a picture.") });
    await choose(picture);
    expect(await screen.findByText(messages.photoType)).toBeInTheDocument();
    expect(fetch.mock.calls.some(([url]) => String(url).endsWith("/photo"))).toBe(false);
  });

  it("removes the photo", async () => {
    open("/media/att_1", {
      "/v1/providers/prv_1/photo": (init) => {
        expect(JSON.parse(String(init?.body))).toEqual({ attachment_id: null });
        return ok(provider(null));
      },
    });
    fireEvent.click(await screen.findByRole("button", { name: messages.removePhoto }));
    await waitFor(() => expect(screen.queryByRole("img")).toBeNull());
    expect(screen.queryByRole("button", { name: messages.removePhoto })).toBeNull();
  });
});
