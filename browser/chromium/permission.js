document.getElementById('grant').onclick = async () => {
  const result = document.getElementById('result');
  try {
    const stream = await navigator.mediaDevices.getUserMedia({ audio: true });
    stream.getTracks().forEach((t) => t.stop()); // granted; nothing is recorded
    result.textContent = 'Done. Close this tab and open Sona from the toolbar again.';
  } catch (err) {
    result.className = 'error';
    result.textContent = `Not allowed: ${err.message}`;
  }
};
