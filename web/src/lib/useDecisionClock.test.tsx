import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { useDecisionClock } from "./useDecisionClock";

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

it("measures only active interactions, excluding unattended time, other cards, blur and hidden intervals", () => {
  let ms = 0;
  vi.spyOn(performance, "now").mockImplementation(() => ms);
  vi.spyOn(document, "hasFocus").mockReturnValue(true);
  const hidden = vi.spyOn(document, "hidden", "get").mockReturnValue(false);
  const save = vi.fn();
  function Cards() {
    const clock = useDecisionClock();
    return (
      <>
        {["report", "code"].map((id) => (
          <button
            key={id}
            {...clock.bind(id)}
            onClick={() => save(clock.read(id))}
          >
            {id}
          </button>
        ))}
      </>
    );
  }
  render(<Cards />);
  const report = screen.getByText("report");
  const code = screen.getByText("code");
  ms = 3_600_000;
  fireEvent.keyDown(report);
  ms += 800;
  fireEvent.keyDown(report);
  ms += 30_000;
  fireEvent.keyDown(report);
  ms += 3000;
  fireEvent.blur(window);
  ms += 5000;
  fireEvent.keyDown(report);
  ms += 100;
  fireEvent.keyDown(code);
  ms += 700;
  fireEvent.keyDown(code);
  hidden.mockReturnValue(true);
  fireEvent(document, new Event("visibilitychange"));
  ms += 10000;
  hidden.mockReturnValue(false);
  fireEvent(document, new Event("visibilitychange"));
  fireEvent.click(code);
  fireEvent.keyDown(report);
  ms += 400;
  fireEvent.click(report);
  expect(save.mock.calls).toEqual([[700], [1200]]);
});

it("preserves accumulated duration when focus moves within the same decision form", () => {
  let ms = 10_000;
  vi.spyOn(performance, "now").mockImplementation(() => ms);
  vi.spyOn(document, "hasFocus").mockReturnValue(true);
  vi.spyOn(document, "hidden", "get").mockReturnValue(false);
  let measured: number | undefined;
  function Form() {
    const clock = useDecisionClock();
    return (
      <form {...clock.bind("d1")}>
        <input aria-label="first" />
        <button
          type="button"
          onClick={() => {
            measured = clock.read("d1");
          }}
        >
          submit
        </button>
      </form>
    );
  }
  render(<Form />);
  const input = screen.getByLabelText("first");
  const submit = screen.getByText("submit");
  fireEvent.focus(input);
  ms += 4_200;
  fireEvent.blur(input, { relatedTarget: submit });
  fireEvent.focus(submit);
  fireEvent.click(submit);
  expect(measured).toBe(4_200);
});
