FROM --platform=linux/amd64 ghcr.io/usace-cloud-compute/cc-hdf5-ras-base:v2.2.0 as builder

#FROM ras-hdf5-base:latest as builder

ENV GOROOT=/go
ENV GOPATH=/src/go
ENV PATH=/go/bin:$PATH
ENV RAS_LIB_PATH=/ras/libs:/ras/libs/mkl:/ras/libs/rhel_8
ENV LD_LIBRARY_PATH=$RAS_LIB_PATH:/usr/local/lib64:/usr/local/lib

#names specific to artifacts downloaded from cloud-wat-resources on the HEC Nexus.  Replace version number in all args. Currently available 610,631,641. -bbb 20240229
ARG RAS_DEPLOYMENT=EngineOnly
ARG GOVERSION=1.27.4
ARG GOBINARCH=linux-amd64
ARG RAS_VERSION=HEC-RAS_641_Linux
ARG RAS_ARCHIVE=${RAS_VERSION}_${RAS_DEPLOYMENT}.zip
ARG NEXUS_RAS_URL=https://www.hec.usace.army.mil/nexus/repository/cloud-wat-resources/ras/${RAS_ARCHIVE}

RUN mkdir -p /ras/libs &&\
    mkdir -p /ras/bin &&\
    wget ${NEXUS_RAS_URL} &&\ 
    unzip ${RAS_ARCHIVE} &&\
    mv /${RAS_VERSION}_${RAS_DEPLOYMENT}/libs /ras &&\
    mv /${RAS_VERSION}_${RAS_DEPLOYMENT}/bin /ras &&\
    chmod -R +x /ras/* &&\ 
    wget https://go.dev/dl/go${GOVERSION}.${GOBINARCH}.tar.gz -P / &&\
    tar -xvzf go${GOVERSION}.${GOBINARCH}.tar.gz -C / &&\
    mkdir -p src/ras-runner

COPY ./ /src/ras-runner

RUN mv /src/ras-runner/docker/run-scripts/${RAS_VERSION}/* /src/ras-runner 

RUN cd /src/ras-runner &&\
    go mod tidy &&\
    make build 

FROM --platform=linux/amd64 rockylinux:8 as prod

ENV RAS_LIB_PATH=/ras/libs:/ras/libs/mkl:/ras/libs/rhel_8
ENV LD_LIBRARY_PATH=$RAS_LIB_PATH:/usr/local/lib64:/usr/local/lib
ENV PATH=/ras/bin:/ras:$PATH

RUN mkdir -p /sim/model

#Core libraries
COPY --from=builder /usr/local /usr/local
#RAS Binaries
COPY --from=builder /ras /ras
#cc-ras-runner binary
COPY --from=builder /src/ras-runner/dist/ras-runner /ras/ras-runner
#geom preproc script
COPY --from=builder /src/ras-runner/run-geom-preproc.sh /ras/
#model run script
COPY --from=builder /src/ras-runner/run-model.sh /ras/

RUN chmod +x /ras/run-model.sh &&\
    chmod +x /ras/run-geom-preproc.sh

CMD ["/ras/ras-runner"]