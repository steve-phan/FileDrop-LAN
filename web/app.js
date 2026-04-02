(() => {
  const token = new URLSearchParams(window.location.search).get("token");
  const statusEl = document.getElementById("status");
  const fileListEl = document.getElementById("fileList");
  const progressEl = document.getElementById("progress");
  const dropzone = document.getElementById("dropzone");
  const pickBtn = document.getElementById("pickBtn");
  const fileInput = document.getElementById("fileInput");

  function setStatus(msg, isError) {
    statusEl.textContent = msg || "";
    statusEl.style.color = isError ? "#b00020" : "#222";
  }

  function resetUI() {
    fileListEl.innerHTML = "";
    progressEl.hidden = true;
    progressEl.value = 0;
    setStatus("");
  }

  function renderFileNames(files) {
    fileListEl.innerHTML = "";
    for (const f of files) {
      const li = document.createElement("li");
      li.textContent = `${f.name} (${formatBytes(f.size)})`;
      fileListEl.appendChild(li);
    }
  }

  function formatBytes(bytes) {
    if (!Number.isFinite(bytes) || bytes < 0) return "0 B";
    const units = ["B", "KB", "MB", "GB"];
    let u = 0;
    let v = bytes;
    while (v >= 1024 && u < units.length - 1) {
      v /= 1024;
      u++;
    }
    return `${v.toFixed(v >= 10 || u === 0 ? 0 : 1)} ${units[u]}`;
  }

  function requireToken() {
    if (!token) {
      setStatus("Missing token in URL. Re-open the page from the desktop app output.", true);
      return false;
    }
    return true;
  }

  async function handleFiles(fileList) {
    const files = Array.from(fileList || []);
    if (files.length === 0) return;

    if (!requireToken()) return;
    resetUI();
    renderFileNames(files);

    const url = `/upload?token=${encodeURIComponent(token)}`;
    const form = new FormData();
    for (const f of files) {
      // Field name must be `file` to match the server handler.
      form.append("file", f, f.name);
    }

    const xhr = new XMLHttpRequest();
    xhr.open("POST", url, true);

    xhr.upload.onprogress = (e) => {
      if (!e.lengthComputable) return;
      progressEl.hidden = false;
      progressEl.value = Math.round((e.loaded / e.total) * 100);
    };

    xhr.onload = () => {
      progressEl.hidden = false;
      progressEl.value = 100;

      if (xhr.status >= 200 && xhr.status < 300) {
        try {
          const data = JSON.parse(xhr.responseText || "{}");
          const saved = Array.isArray(data.saved) ? data.saved.join("\n") : "";
          setStatus(`Upload complete.\nSaved:\n${saved}`, false);
        } catch (_) {
          setStatus("Upload complete.", false);
        }
      } else {
        let msg = `Upload failed (HTTP ${xhr.status}).`;
        try {
          const data = JSON.parse(xhr.responseText || "{}");
          if (data && data.error) msg = data.error;
        } catch (_) {}
        setStatus(msg, true);
      }
    };

    xhr.onerror = () => setStatus("Network error while uploading.", true);

    setStatus("Uploading...");
    xhr.send(form);
  }

  // Drag & drop support.
  function setDrag(isDragOver) {
    if (isDragOver) dropzone.classList.add("dragover");
    else dropzone.classList.remove("dragover");
  }

  dropzone.addEventListener("dragover", (e) => {
    e.preventDefault();
    setDrag(true);
  });
  dropzone.addEventListener("dragleave", () => setDrag(false));
  dropzone.addEventListener("drop", (e) => {
    e.preventDefault();
    setDrag(false);
    const files = e.dataTransfer ? e.dataTransfer.files : null;
    handleFiles(files);
  });

  // Mobile-friendly picker.
  pickBtn.addEventListener("click", () => fileInput.click());
  fileInput.addEventListener("change", () => handleFiles(fileInput.files));

  // Keyboard accessibility: open picker when pressing Enter/Space.
  dropzone.addEventListener("keydown", (e) => {
    if (e.key === "Enter" || e.key === " ") {
      e.preventDefault();
      fileInput.click();
    }
  });

  resetUI();
})();

