// The admin's settings page: the observed-groups list. The fixtures are the
// API's own shape — GET /observe answers with the stored names, PUT sends the
// whole list — because the page renders what the answer says. The caller's
// groups ride in on the plugin context (the hub resolved them for this
// caller), which is where the add-picker draws its choices.
/** @vitest-environment jsdom */
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { SettingsPage } from "./SettingsPage";
import { get, put, user } from "./testing/sdk";
import { httpError } from "./testing/errors";

const OBSERVED = ["forgejo-ai", "forgejo-apps"];

// The groups the hub lists for the caller, as they ride on the context.
const CALLER_GROUPS = [
  { id: "g-1", name: "forgejo-ai", role: "member" },
  { id: "g-2", name: "forgejo-apps", role: "member" },
  { id: "g-3", name: "forgejo-gaming", role: "member" },
];

beforeEach(() => {
  get.mockReset();
  put.mockReset();
  user.isAdmin = true;
  user.username = "acme-admin";
  user.groups = [...CALLER_GROUPS];
});

afterEach(() => {
  cleanup();
});

function observes(groups: string[]): void {
  get.mockResolvedValue({ groups });
}

describe("SettingsPage", () => {
  it("lists the observed groups", async () => {
    observes(OBSERVED);
    render(<SettingsPage />);

    expect(await screen.findByText("forgejo-ai")).toBeDefined();
    expect(screen.getByText("forgejo-apps")).toBeDefined();
    expect(get).toHaveBeenCalledWith("/observe");
  });

  it("adds a group and removes a group, and Save sends the full list", async () => {
    observes(OBSERVED);
    put.mockResolvedValue({ groups: ["forgejo-apps", "forgejo-gaming"], warnings: [] });
    render(<SettingsPage />);
    await screen.findByText("forgejo-apps");

    // Add: pick a group the hub lists for the caller, then add it to the draft.
    const picker = screen.getByRole("combobox", { name: /group/i });
    await userEvent.selectOptions(picker, "forgejo-gaming");
    await userEvent.click(screen.getByRole("button", { name: "Add" }));
    expect(screen.getByText("forgejo-gaming")).toBeDefined();

    // Remove: the draft drops it again.
    await userEvent.click(screen.getByRole("button", { name: /remove forgejo-ai/i }));
    // Gone from the draft: the row and its remove button (the add-picker may
    // still list it — it is not observed, so it stays a choice).
    expect(screen.queryByRole("button", { name: /remove forgejo-ai/i })).toBeNull();

    // Save replaces the whole list.
    await userEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(put).toHaveBeenCalledWith("/observe", { groups: ["forgejo-apps", "forgejo-gaming"] }));
  });

  it("shows the 403 message when the caller is not an admin", async () => {
    observes(OBSERVED);
    put.mockRejectedValue(httpError("admin only", { status: 403 }));
    render(<SettingsPage />);
    await screen.findByText("forgejo-ai");

    // A change first, so Save is not the disabled pristine form.
    await userEvent.click(screen.getByRole("button", { name: /remove forgejo-ai/i }));
    await userEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("admin only")).toBeDefined();
    // Nothing changed: the stored list still stands.
    expect(screen.getByText("forgejo-ai")).toBeDefined();
  });

  it("shows the warnings the save answered, without error styling", async () => {
    observes(OBSERVED);
    put.mockResolvedValue({
      groups: ["forgejo-apps"],
      warnings: ["no agents visible in group nope (typo, or not created yet?)"],
    });
    render(<SettingsPage />);
    await screen.findByText("forgejo-ai");

    await userEvent.click(screen.getByRole("button", { name: /remove forgejo-ai/i }));
    await userEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText(/no agents visible in group nope/)).toBeDefined();
    // The warnings are a calm notice, not an error: no error styling is drawn.
    const notice = screen.getByTestId("notice");
    expect(notice.getAttribute("data-variant")).toBe("info");
    expect(screen.queryByText("admin only")).toBeNull();
  });

  it("shows no edit controls to a non-admin", async () => {
    user.isAdmin = false;
    observes(OBSERVED);
    render(<SettingsPage />);

    expect(await screen.findByText("forgejo-ai")).toBeDefined();
    const panel = screen.getByTestId("panel");
    expect(within(panel).queryByRole("button", { name: "Save" })).toBeNull();
    expect(within(panel).queryByRole("button", { name: "Add" })).toBeNull();
    expect(within(panel).queryByRole("combobox")).toBeNull();
    expect(put).not.toHaveBeenCalled();
  });
});
