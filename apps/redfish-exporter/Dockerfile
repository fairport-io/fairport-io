FROM python:3.13-slim AS build
WORKDIR /app
RUN pip install --no-cache-dir PyYAML==6.0.3
COPY exporter.py .
USER 65532
EXPOSE 9610
ENTRYPOINT ["python", "-B", "exporter.py"]

FROM build AS test
COPY test_exporter.py .
RUN python -B -m unittest -v
