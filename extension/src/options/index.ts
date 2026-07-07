import { getPolicy, setPolicy } from "../shared/policy";

async function render() {
  const app = document.getElementById("app")!;
  const policy = await getPolicy();

  app.innerHTML = `
    <h1>Isolation Policy</h1>
    <p>One domain per line. Subdomains are matched automatically.</p>
    <textarea id="domains" rows="10" cols="50"></textarea>
    <br />
    <button id="save">Save</button>
    <span id="status"></span>
  `;

  // Set via .value (not interpolated into the innerHTML template above) so a
  // stored domain value can never be parsed as HTML/break out of the
  // textarea (stored-self-XSS).
  const domainsEl = document.getElementById("domains") as HTMLTextAreaElement;
  domainsEl.value = policy.domains.join("\n");

  document.getElementById("save")!.addEventListener("click", async () => {
    const textarea = document.getElementById("domains") as HTMLTextAreaElement;
    const domains = textarea.value
      .split("\n")
      .map((d) => d.trim())
      .filter((d) => d.length > 0);
    await setPolicy(domains);
    document.getElementById("status")!.textContent = "Saved.";
  });
}

render();
