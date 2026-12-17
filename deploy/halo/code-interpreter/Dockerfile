FROM python:3.12-slim-bookworm

RUN pip install --no-cache-dir \
    jupyter-server==2.17.0 \
    ipykernel==6.30.1 \
    python-docx==1.2.0 \
    openpyxl==3.1.5

RUN useradd --create-home --uid 10001 interpreter
USER interpreter

ENV JUPYTER_CONFIG_DIR=/tmp/jupyter-config \
    JUPYTER_DATA_DIR=/tmp/jupyter-data \
    JUPYTER_RUNTIME_DIR=/tmp/jupyter-runtime \
    IPYTHONDIR=/tmp/ipython
WORKDIR /tmp

CMD ["jupyter", "server", "--ServerApp.ip=0.0.0.0", "--ServerApp.port=8888", "--ServerApp.port_retries=0", "--ServerApp.open_browser=False", "--ServerApp.allow_remote_access=True", "--ServerApp.root_dir=/tmp", "--ServerApp.log_level=WARN"]
