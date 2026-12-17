import asyncio
import logging
import time

from open_webui.internal.db import get_db
from open_webui.models.files import File, FileModel, Files
from open_webui.storage.provider import Storage


log = logging.getLogger(__name__)
RETENTION_SECONDS = 24 * 60 * 60
CLEANUP_INTERVAL_SECONDS = 60
DOCUMENT_EXTENSIONS = (".docx", ".md", ".xlsx")


def is_generated_document(file: File | FileModel | None) -> bool:
    if file is None or not (file.filename or "").lower().endswith(DOCUMENT_EXTENSIONS):
        return False

    metadata = file.meta
    if not isinstance(metadata, dict):
        return False

    # Uploads have processing metadata outside their caller-supplied data.
    source_metadata = metadata.get("data")
    return (
        isinstance(source_metadata, dict)
        and source_metadata.get("source") == "code_interpreter"
        and "processing_mode" not in metadata
        and "resolved_processing_mode" not in metadata
    )


def is_expired_generated_document(
    file: File | FileModel | None, cutoff: int | None = None
) -> bool:
    if cutoff is None:
        cutoff = int(time.time()) - RETENTION_SECONDS

    return (
        file is not None
        and file.created_at is not None
        and file.created_at <= cutoff
        and is_generated_document(file)
    )


def generated_document_download_headers(file: FileModel) -> dict[str, str]:
    return {"Cache-Control": "private, no-store"} if is_generated_document(file) else {}


def delete_expired_generated_documents() -> None:
    cutoff = int(time.time()) - RETENTION_SECONDS
    with get_db() as db:
        candidates = db.query(File).filter(
            File.created_at <= cutoff,
            File.meta["data"]["source"].as_string() == "code_interpreter",
        ).all()

    removed = 0
    for file in candidates:
        if not is_expired_generated_document(file, cutoff):
            continue

        try:
            if file.path:
                Storage.delete_file(file.path)
        except FileNotFoundError:
            # Another cleanup or a manual deletion may have removed the bytes.
            pass
        except Exception:
            log.exception("Could not remove expired document bytes for %s", file.id)
            continue

        # Keep the record until the bytes are gone so a failed deletion is retried.
        if Files.delete_file_by_id(file.id):
            removed += 1
        else:
            log.warning("Could not remove expired document record %s", file.id)

    if removed:
        log.info("Removed %d expired generated documents", removed)


async def run_generated_document_cleanup() -> None:
    while True:
        try:
            await asyncio.to_thread(delete_expired_generated_documents)
        except Exception:
            log.exception("Generated document cleanup failed")
        await asyncio.sleep(CLEANUP_INTERVAL_SECONDS)
