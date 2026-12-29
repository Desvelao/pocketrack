# Builds the documentation site (mkdocs.yml). git is for mike, which keeps the versions in the gh-pages branch.
FROM python:3.13.18-bookworm
ENV PYTHONDONTWRITEBYTECODE=1
COPY requirements.txt /tmp/requirements.txt
RUN pip install --no-cache-dir --require-hashes -r /tmp/requirements.txt
WORKDIR /workspace
